<?php

namespace Tether\Commands\Inbox;

use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;
use Tether\Services\Channel\ChannelStore;

/** Full port of read.php --mark-read. */
final class MarkReadCommand extends Command
{
    public function name(): string
    {
        return 'inbox:mark-read';
    }

    public function description(): string
    {
        return 'Mark message ids read ("all" = every unread; use sparingly).';
    }

    public function usage(): string
    {
        return 'php .tether/tether inbox:mark-read <id[,id2]...>|all';
    }

    public function handle(Input $input, Output $output): int
    {
        $ids = $input->idList();
        if ($ids === []) {
            $output->error('Provide message ids (comma/space separated) or "all".');

            return ExitCode::ERROR;
        }

        $all = count($ids) === 1 && strtolower($ids[0]) === 'all';
        $ok = (new ChannelStore)->markRead($all ? null : $ids);
        $scope = $all ? 'all unread' : implode(', ', $ids);

        // Handled = gone: drop every read message right away so the channel
        // never shows stale entries (the listener's 60s TTL prune stays as a
        // backstop for read messages that never pass through this command).
        // Telegram update offsets prevent redelivery, so losing the id-dedup
        // history for read messages is safe.
        if ($ok) {
            tether_prune_read(-1);
        }

        $output->line($ok ? "Marked read: {$scope}." : 'Failed to mark read.');

        return $ok ? ExitCode::OK : ExitCode::ERROR;
    }
}
