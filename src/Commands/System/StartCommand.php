<?php

namespace Tether\Commands\System;

use Tether\Console\Command;
use Tether\Console\Input;
use Tether\Console\Kernel;
use Tether\Console\Output;
use Tether\Services\System\Daemons;

/**
 * Session bootstrap, identical on macOS, Linux and Windows: preflight, make sure
 * the Telegram listener runs (in the app container when TETHER_APP_CONTAINER
 * names a running one, else detached on the host), optionally the coach
 * listener, then print the task queue and unread messages. Idempotent: it never
 * starts a second listener.
 *
 * Exit codes: 0 = ready, 1 = preflight failed or a listener could not start.
 */
final class StartCommand extends Command
{
    public function name(): string
    {
        return 'system:start';
    }

    public function description(): string
    {
        return 'Bootstrap (any OS): preflight, ensure the Telegram listener runs, print tasks + unread. Idempotent.';
    }

    public function usage(): string
    {
        return 'php .tether/tether system:start';
    }

    public function handle(Input $input, Output $output): int
    {
        if ((new PreflightCommand)->handle(new Input([]), $output) !== 0) {
            $output->line('PREFLIGHT FAILED — fix the above, then re-run the kickoff.');

            return 1;
        }

        $toolDir = tether_dir();
        foreach (['logs', 'runtime'] as $dir) {
            if (! is_dir($toolDir.'/'.$dir)) {
                mkdir($toolDir.'/'.$dir, 0775, true);
            }
        }

        // A fresh install ships without a channel file; create a clean one.
        if (! is_file(tether_channel())) {
            $this->seedChannel(tether_channel(), $output);
        }

        $output->line('== Tether bootstrap ==');
        $output->line('');
        $output->line('== HARD CONSTRAINTS (non-negotiable) ==');
        $output->line('  1. Subagents — FORBIDDEN. Never invoke the host subagent tool (Task/Agent/spawn).');
        $output->line('     Not the same as tether tasks (tether task:* is fine). Do all search/read yourself.');
        $output->line('  2. AskQuestion tool — FORBIDDEN. Ask ONLY via questions_for_user in the tether.');
        $output->line('  3. NEVER deploy or run destructive actions without explicit permission.');
        $output->line("  4. Channel writes go through 'tether state:write' over stdin (no temp files, no blind overwrite).");
        $output->line('  5. TELEGRAM ONLY: never respond in the desktop chat (no replies, heartbeats, recaps or summaries).');
        $output->line('');

        $daemons = Daemons::fromEnv();
        $ok = $this->ensureMainListener($daemons, $toolDir, $output);
        if ($this->coachEnabled()) {
            $ok = $this->ensureCoachListener($daemons, $toolDir, $output) && $ok;
        }

        $kernel = Kernel::boot();
        $output->line('');
        $output->line('== Tasks ==');
        $kernel->run(['task:list']);
        $output->line('');
        $output->line('== Unread messages ==');
        $kernel->run(['inbox:read', '--peek']);
        $output->line('');
        $output->line('Ready. Begin the poll loop per .tether/docs/coder-polling.md (never stop polling).');

        return $ok ? 0 : 1;
    }

    private function ensureMainListener(Daemons $daemons, string $toolDir, Output $output): bool
    {
        if ($daemons->containerRunning()) {
            if ($daemons->containerMainListenerRunning()) {
                $output->line('Listener: already running in the container.');

                return true;
            }

            return $this->report($daemons->spawnInContainer(['system:listen']), 'Listener: started in the container.', $output);
        }

        if ($daemons->hostMainListeners() !== []) {
            $output->line('Listener: already running on host.');

            return true;
        }

        return $this->report(
            // The listener writes listen.log itself (tether_log); its raw stdout
            // and stderr go elsewhere so every line is not logged twice.
            $daemons->spawnOnHost(['system:listen'], $toolDir.'/logs/listen.out.log'),
            'Listener: started on host.',
            $output,
        );
    }

    /**
     * The isolated coach listener: its own channel and offset file, so it never
     * touches the coder/supervisor loop. Credentials resolve by --role=coach.
     */
    private function ensureCoachListener(Daemons $daemons, string $toolDir, Output $output): bool
    {
        $channel = tether_env('TETHER_CHANNEL_FILE');
        $offset = tether_env('TETHER_OFFSET_FILE');

        if ($daemons->containerRunning()) {
            if ($daemons->containerCoachListenerRunning()) {
                $output->line('Coach listener: already running in the container.');

                return true;
            }
            $this->seedChannel($channel ?? $toolDir.'/coach_channel.json', $output);
            $env = [
                'TETHER_CHANNEL_FILE' => $channel ?? '.tether/coach_channel.json',
                'TETHER_OFFSET_FILE' => $offset ?? '.tether/runtime/telegram_offset_coach.txt',
            ];

            return $this->report($daemons->spawnInContainer(['system:listen', '--role=coach'], $env), 'Coach listener: started in the container.', $output);
        }

        if ($daemons->hostCoachListeners() !== []) {
            $output->line('Coach listener: already running on host.');

            return true;
        }
        $channel ??= $toolDir.'/coach_channel.json';
        $this->seedChannel($channel, $output);
        $env = [
            'TETHER_CHANNEL_FILE' => $channel,
            'TETHER_OFFSET_FILE' => $offset ?? $toolDir.'/runtime/telegram_offset_coach.txt',
        ];

        return $this->report(
            $daemons->spawnOnHost(['system:listen', '--role=coach'], $toolDir.'/logs/listen-coach.log', $env),
            'Coach listener: started on host.',
            $output,
        );
    }

    private function coachEnabled(): bool
    {
        return tether_env('TETHER_ROLE') === 'coach'
            && tether_env('TELEGRAM_COACH_BOT_TOKEN') !== null
            && tether_env('TELEGRAM_COACH_CHAT_ID') !== null;
    }

    private function seedChannel(string $file, Output $output): void
    {
        $file = tether_resolve_path($file);
        if (is_file($file)) {
            return;
        }
        file_put_contents($file, json_encode(tether_initial_channel(), JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES).PHP_EOL);
        $output->line("Channel: created {$file}.");
    }

    private function report(bool $ok, string $success, Output $output): bool
    {
        $output->line($ok ? $success : 'Listener: FAILED to start - see logs/listen.log, or run system:doctor.');

        return $ok;
    }
}
