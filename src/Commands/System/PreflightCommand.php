<?php

namespace Tether\Commands\System;

use Tether\Console\Command;
use Tether\Console\Input;
use Tether\Console\Output;

/**
 * Pre-start sanity check, run FIRST by system:start.
 *
 * Verifies the session can reach Telegram at all before any listener is
 * started: layout (installed vs standalone), the CLI entry under the root, the
 * Telegram env vars (never printed, only set/missing) and writable runtime and
 * logs folders. Read-only and offline.
 *
 * Exit codes: 0 = ready, 1 = at least one problem (each printed with its fix).
 */
final class PreflightCommand extends Command
{
    public function name(): string
    {
        return 'system:preflight';
    }

    public function description(): string
    {
        return 'Pre-start check: layout, .tether path, Telegram env vars, writable runtime/logs (--json).';
    }

    public function usage(): string
    {
        return 'php .tether/tether system:preflight [--json]';
    }

    public function handle(Input $input, Output $output): int
    {
        $root = tether_root();
        $tool = realpath(tether_dir()) ?: tether_dir();
        $mode = $tool === $root ? 'standalone' : 'installed';

        $problems = [];

        $entry = $tool.'/tether';
        $entryOk = is_file($entry);
        if (! $entryOk) {
            $problems[] = [
                'problem' => "{$entry} not found",
                'fix' => $mode === 'standalone'
                    ? 'install tether into your project instead: from the project root run `git clone https://github.com/mrmacsi/any-loop tether` (see README "Install")'
                    : 'open the agent session in the project root that contains '.tether_rel_dir().'/',
            ];
        }

        $token = tether_env('TELEGRAM_BOT_TOKEN') !== null;
        $chat = tether_env('TELEGRAM_CHAT_ID') !== null;
        $missing = array_values(array_filter([
            $token ? null : 'TELEGRAM_BOT_TOKEN',
            $chat ? null : 'TELEGRAM_CHAT_ID',
        ]));
        if ($missing !== []) {
            $problems[] = [
                'problem' => implode(' and ', $missing).' missing',
                'fix' => "add TELEGRAM_BOT_TOKEN=... and TELEGRAM_CHAT_ID=... to {$root}/.env",
            ];
        }

        $dirs = [];
        foreach (['runtime', 'logs'] as $name) {
            $dir = $tool.'/'.$name;
            $ok = $this->writableOrCreatable($dir);
            $dirs[$name] = $ok;
            if (! $ok) {
                $problems[] = [
                    'problem' => "{$dir} is not writable or creatable",
                    'fix' => "make {$tool} writable for the current user (e.g. chmod -R u+w {$tool})",
                ];
            }
        }

        $ok = $problems === [];

        if ($input->hasFlag('json')) {
            $output->json([
                'healthy' => $ok,
                'mode' => $mode,
                'root' => $root,
                'tool_dir' => $tool,
                'tether_entry' => $entryOk,
                'telegram_bot_token' => $token ? 'set' : 'missing',
                'telegram_chat_id' => $chat ? 'set' : 'missing',
                'runtime_writable' => $dirs['runtime'],
                'logs_writable' => $dirs['logs'],
                'problems' => $problems,
            ]);

            return $ok ? 0 : 1;
        }

        $output->line('== Tether preflight ==');
        $output->line("mode={$mode}");
        $output->line("root={$root}");
        $output->line("tool_dir={$tool}");
        $output->line('cli: '.tether_cli().' ('.($entryOk ? 'found' : 'missing').')');
        $output->line('TELEGRAM_BOT_TOKEN: '.($token ? 'set' : 'missing'));
        $output->line('TELEGRAM_CHAT_ID: '.($chat ? 'set' : 'missing'));
        $output->line('runtime dir: '.($dirs['runtime'] ? 'writable' : 'NOT writable'));
        $output->line('logs dir: '.($dirs['logs'] ? 'writable' : 'NOT writable'));
        foreach ($problems as $p) {
            $output->line('');
            $output->line('PROBLEM: '.$p['problem']);
            $output->line('FIX: '.$p['fix']);
        }
        $output->line('');
        $output->line('Result: '.($ok ? 'READY' : 'NOT READY'));

        return $ok ? 0 : 1;
    }

    /** Writable if it exists, else creatable (nearest existing ancestor is writable). */
    private function writableOrCreatable(string $dir): bool
    {
        while (! file_exists($dir)) {
            $parent = dirname($dir);
            if ($parent === $dir) {
                return false;
            }
            $dir = $parent;
        }

        return is_dir($dir) && is_writable($dir);
    }
}
