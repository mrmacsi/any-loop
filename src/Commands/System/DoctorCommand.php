<?php

namespace Tether\Commands\System;

use Tether\Console\Command;
use Tether\Console\Input;
use Tether\Console\Output;
use Throwable;

/**
 * Tether comms health-check ("doctor"), native port of the retired
 * old/doctor.php.
 *
 * Verifies that the inbound path the human depends on is actually working, so
 * a silently-dead coder listener (the bug where start.sh's container check
 * matched the coach and never started the coder) can never go unnoticed again.
 *
 * Checks performed:
 *   1. CODER listener process alive (container first, host fallback). The
 *      coder listener is the ONLY consumer of the coder bot's messages AND
 *      poll_answer votes — if it is down, the human's replies/poll taps are
 *      invisible.
 *   2. COACH listener alive (only reported when coach creds are configured).
 *   3. Coder bot reachable via getMe (validates token + network WITHOUT
 *      touching getUpdates, so it never steals updates from the listener).
 *   4. Inbound freshness: current offset, last log line, recent error count.
 *   5. Pending poll answers (poll_state.json) so unanswered polls are visible.
 *
 * Exit codes: 0 = healthy (coder listener up AND coder bot reachable),
 *             1 = unhealthy (something the human relies on is broken).
 *
 * NOTE: read-only. It never calls getUpdates and never restarts anything —
 * run `bash .tether/scripts/start.sh` (idempotent) to (re)start a listener.
 */
final class DoctorCommand extends Command
{
    public function name(): string
    {
        return 'system:doctor';
    }

    public function description(): string
    {
        return 'Comms health-check: listener processes, bot reachability, inbound freshness, pending polls (--json).';
    }

    public function usage(): string
    {
        return 'php .tether/tether system:doctor [--json]';
    }

    public function handle(Input $input, Output $output): int
    {
        $appContainer = getenv('TETHER_APP_CONTAINER') ?: '';

        // Run a shell command and return trimmed stdout (empty on failure).
        $sh = static function (string $cmd): string {
            $out = @shell_exec($cmd.' '.tether_null_redirect());

            return is_string($out) ? trim($out) : '';
        };

        $containerRunning = static function (string $name) use ($sh): bool {
            $names = $sh('docker ps --format "{{.Names}}"');

            return $name !== '' && $names !== '' && in_array($name, preg_split('/\R/', $names) ?: [], true);
        };

        // Detect a listener process. $coach=false matches the MAIN (coder)
        // listener and EXCLUDES `--role=coach`; $coach=true matches only the
        // coach listener.
        $detectListener = static function (bool $coach) use ($sh, $appContainer, $containerRunning): array {
            if ($containerRunning($appContainer)) {
                $raw = $sh('docker exec '.escapeshellarg($appContainer)." sh -c \"ps -eo args | grep '[t]ether.*listen.php'\"");
            } else {
                $raw = $sh("ps -eo args= | grep '[t]ether.*listen.php'");
            }
            if ($raw === '') {
                return [];
            }
            $out = [];
            foreach (preg_split('/\R/', $raw) ?: [] as $line) {
                $line = trim($line);
                if ($line === '') {
                    continue;
                }
                $isCoach = str_contains($line, '--role=coach');
                if ($coach === $isCoach) {
                    $out[] = $line;
                }
            }

            return $out;
        };

        // 1 + 2. Listener processes.
        $coderProcs = $detectListener(false);
        $coachProcs = $detectListener(true);
        $coderUp = $coderProcs !== [];

        // 3. Coder bot reachable (getMe, no getUpdates).
        $botOk = false;
        $botName = null;
        $botError = null;
        try {
            ['bot_token' => $token] = tether_telegram_credentials('coder');
            $resp = tether_telegram_call($token, 'getMe', [], 15);
            $botOk = (bool) ($resp['ok'] ?? false) && (bool) ($resp['body']['ok'] ?? false);
            $botName = $resp['body']['result']['username'] ?? null;
            if (! $botOk) {
                $botError = 'getMe HTTP '.(string) ($resp['status'] ?? 0);
            }
        } catch (Throwable $e) {
            $botError = $e->getMessage();
        }

        // 4. Inbound freshness.
        $offsetFile = tether_offset_file();
        $offset = is_file($offsetFile) ? trim((string) file_get_contents($offsetFile)) : null;

        $logFile = tether_dir().'/logs/listen.log';
        $lastLog = null;
        $recentErrors = 0;
        if (is_file($logFile)) {
            $tail = preg_split('/\R/', (string) $sh('tail -n 40 '.escapeshellarg($logFile))) ?: [];
            $tail = array_values(array_filter($tail, static fn ($l): bool => trim((string) $l) !== ''));
            $lastLog = $tail === [] ? null : end($tail);
            foreach ($tail as $l) {
                if (stripos((string) $l, 'Poll failed') !== false || stripos((string) $l, 'error') !== false) {
                    $recentErrors++;
                }
            }
        }

        // 5. Pending poll answers.
        $pollPending = [];
        $pollAnswered = 0;
        foreach (tether_poll_state_load() as $meta) {
            if (! is_array($meta)) {
                continue;
            }
            if (($meta['answered'] ?? false) === true) {
                $pollAnswered++;
            } else {
                $pollPending[] = 'Q'.((string) ($meta['question_id'] ?? '?'));
            }
        }

        $healthy = $coderUp && $botOk;

        if ($input->hasFlag('json')) {
            $output->json([
                'healthy' => $healthy,
                'coder_listener_up' => $coderUp,
                'coder_listener_procs' => $coderProcs,
                'coach_listener_up' => $coachProcs !== [],
                'bot_reachable' => $botOk,
                'bot_username' => $botName,
                'bot_error' => $botError,
                'offset' => $offset,
                'last_log' => $lastLog,
                'recent_errors' => $recentErrors,
                'polls_answered' => $pollAnswered,
                'polls_pending' => $pollPending,
            ]);

            return $healthy ? 0 : 1;
        }

        $mark = static fn (bool $ok): string => $ok ? 'OK ' : 'FAIL';
        $output->line('== Tether comms doctor ==');
        $output->line('['.$mark($coderUp).'] Coder listener (consumes messages + poll votes)');
        if (! $coderUp) {
            $output->line('       -> DOWN. Run: bash .tether/scripts/start.sh   (it (re)starts the coder listener)');
        }
        $output->line('['.($coachProcs !== [] ? 'OK ' : '-- ').'] Coach listener'.($coachProcs === [] ? ' (not running / not configured)' : ''));
        $output->line('['.$mark($botOk).'] Coder bot reachable'.($botName ? " (@{$botName})" : '').($botError ? " — {$botError}" : ''));
        $output->line("     offset={$offset}; recent_errors={$recentErrors}");
        if ($lastLog !== null) {
            $output->line("     last log: {$lastLog}");
        }
        $output->line("     polls: {$pollAnswered} answered, ".count($pollPending).' pending'.($pollPending !== [] ? ' ('.implode(', ', $pollPending).')' : ''));
        $output->line('');
        $output->line('Result: '.($healthy ? 'HEALTHY' : 'UNHEALTHY'));

        return $healthy ? 0 : 1;
    }
}
