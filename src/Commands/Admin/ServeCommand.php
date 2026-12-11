<?php

namespace Tether\Commands\Admin;

use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;
use Tether\Services\Telegram\Notifier;
use Throwable;

final class ServeCommand extends Command
{
    public function name(): string
    {
        return 'admin:serve';
    }

    public function description(): string
    {
        return 'Local admin page to view/edit prompts and the channel JSON (127.0.0.1 only).';
    }

    public function usage(): string
    {
        return 'php .tether/tether admin:serve [--host=127.0.0.1] [--port=8787] [--notify]';
    }

    public function handle(Input $input, Output $output): int
    {
        $port = (int) ($input->flag('port') ?: 8787);
        if ($port < 1 || $port > 65535) {
            $output->error('Invalid --port');

            return ExitCode::ERROR;
        }

        $host = (string) ($input->flag('host') ?: '127.0.0.1');

        // Per-process CSRF token, inherited by the php -S child via env.
        putenv('TETHER_ADMIN_CSRF='.bin2hex(random_bytes(16)));
        $output->line("any-loop admin: http://127.0.0.1:{$port}/");
        if ($input->hasFlag('notify')) {
            try {
                ['bot_token' => $token, 'chat_id' => $chatId] = tether_telegram_credentials();
                if (! (new Notifier($token, $chatId))->sendTextChunks("any-loop admin: http://127.0.0.1:{$port}/")) {
                    $output->line('Warning: Telegram admin link not sent.');
                }
            } catch (Throwable $e) {
                $output->line('Warning: Telegram admin link not sent: '.$e->getMessage());
            }
        }
        passthru('php -S '.escapeshellarg($host).':'.$port.' -t '.escapeshellarg(tether_dir().'/admin'), $code);

        return $code === 0 ? ExitCode::OK : ExitCode::ERROR;
    }
}
