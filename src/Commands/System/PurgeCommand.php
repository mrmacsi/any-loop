<?php

namespace Tether\Commands\System;

use RuntimeException;
use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;

/**
 * Purge recent Telegram chat messages with the bot (native port of the
 * retired old/purge.php).
 *
 * Telegram's Bot API has no "clear history" and bots cannot list past
 * messages, but message_ids are sequential per chat. So we send a tiny probe
 * to learn the latest message_id, then walk backwards calling deleteMessage
 * on each id. Messages newer than 48h are deleted; older ones fail
 * harmlessly. We stop after a run of consecutive failures (past the
 * deletable window) or the lookback floor.
 *
 * Note: this deletes ALL messages in range (yours and the bot's) within 48h.
 */
final class PurgeCommand extends Command
{
    public function name(): string
    {
        return 'system:purge';
    }

    public function description(): string
    {
        return 'Delete recent (<48h) Telegram chat messages by walking message ids backwards.';
    }

    public function usage(): string
    {
        return 'php .tether/tether system:purge [--lookback=800] [--max-misses=60] [--quiet]';
    }

    public function handle(Input $input, Output $output): int
    {
        $lookback = max(1, (int) ($input->flag('lookback') ?: 800));
        $maxMisses = max(1, (int) ($input->flag('max-misses') ?: 60));
        $quiet = $input->hasFlag('quiet');

        try {
            ['bot_token' => $token, 'chat_id' => $chatId] = tether_telegram_credentials();
        } catch (RuntimeException $e) {
            $output->error($e->getMessage());

            return ExitCode::ERROR;
        }

        $say = static function (string $msg) use ($quiet, $output): void {
            if (! $quiet) {
                $output->line($msg);
            }
        };

        // Probe to discover the current latest message_id in this chat.
        $probe = tether_telegram_call($token, 'sendMessage', [
            'chat_id' => $chatId,
            'text' => 'purging...',
            'disable_notification' => 'true',
        ], 15);

        $maxId = $probe['body']['result']['message_id'] ?? null;
        if (! is_int($maxId)) {
            $output->error('Could not determine latest message_id (probe failed).');

            return ExitCode::ERROR;
        }

        $floor = max(1, $maxId - $lookback + 1);
        $say("Probe message_id={$maxId}; scanning down to {$floor}.");

        $deleted = 0;
        $misses = 0;

        for ($id = $maxId; $id >= $floor; $id--) {
            $response = tether_telegram_call($token, 'deleteMessage', [
                'chat_id' => $chatId,
                'message_id' => $id,
            ], 15);

            // Rate limited: honor retry_after and retry the same id.
            if ($response['status'] === 429) {
                $retry = (int) ($response['body']['parameters']['retry_after'] ?? 1);
                sleep(max(1, $retry));
                $id++; // retry this id

                continue;
            }

            if ($response['ok'] && ($response['body']['result'] ?? false) === true) {
                $deleted++;
                $misses = 0;

                continue;
            }

            // 400 = message too old (>48h) / already deleted / not found.
            $misses++;
            if ($misses >= $maxMisses) {
                $say("Stopping: {$maxMisses} consecutive non-deletable ids (past the 48h window).");
                break;
            }
        }

        $say("Deleted {$deleted} message(s).");

        return ExitCode::OK;
    }
}
