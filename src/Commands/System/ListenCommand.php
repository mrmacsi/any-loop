<?php

namespace Tether\Commands\System;

use RuntimeException;
use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;
use Tether\Services\Telegram\Listener;
use Throwable;

final class ListenCommand extends Command
{
    public function name(): string
    {
        return 'system:listen';
    }

    public function description(): string
    {
        return 'Telegram getUpdates daemon mirroring messages into the channel (--once, --interval=, --role=).';
    }

    public function usage(): string
    {
        return 'php .tether/tether system:listen [--once] [--interval=5] [--role=coder|coach]';
    }

    public function handle(Input $input, Output $output): int
    {
        $once = $input->hasFlag('once');
        $interval = max(1, (int) ($input->flag('interval') ?: 5));

        // This listener's role: 'coach' for the isolated coach listener
        // (started with --role=coach), otherwise 'coder' (the default main
        // listener). The role only affects inbound routing in a SHARED group
        // chat (see Listener::pollOnce).
        $role = (string) ($input->flag('role') ?: tether_role());

        try {
            // Resolve credentials for THIS listener's role so --role=coach
            // picks up the coach bot/chat from .env directly (no need to
            // override TELEGRAM_BOT_TOKEN).
            ['bot_token' => $token, 'chat_id' => $chatId] = tether_telegram_credentials($role);
        } catch (RuntimeException $e) {
            $output->error($e->getMessage());

            return ExitCode::ERROR;
        }

        if (tether_ensure_channel()) {
            tether_log('Created a clean channel file: '.tether_channel());
        }
        tether_log("Listening for Telegram messages (chat {$chatId}, role {$role}). Channel: ".tether_channel());

        $listener = new Listener($token, $chatId, $role);

        do {
            tether_listener_stamp($role);
            try {
                $written = $listener->pollOnce();
                if ($written > 0) {
                    tether_log("Wrote {$written} message(s) into user_communications.");
                }
                // Tidy up: drop messages that have been read for over a minute.
                tether_prune_read(60);
            } catch (Throwable $e) {
                tether_log('Poll failed: '.$e->getMessage());
            }

            if (! $once) {
                sleep($interval);
            }
        } while (! $once);

        return ExitCode::OK;
    }
}
