<?php

namespace Tether\Commands\Inbox;

use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;
use Tether\Services\Channel\ChannelStore;

/** Full port of read.php (inspection paths). */
final class ReadCommand extends Command
{
    public function name(): string
    {
        return 'inbox:read';
    }

    public function description(): string
    {
        return 'Print unread messages (exit 2 = none). --json for structured output, --all for the full channel, --peek to leave them unread.';
    }

    public function usage(): string
    {
        return 'php .tether/tether inbox:read [--json|--all] [--peek]';
    }

    public function handle(Input $input, Output $output): int
    {
        $store = new ChannelStore;
        $data = $store->read();
        if ($data === null) {
            $output->error('Channel '.tether_channel().' missing or unparseable (user may be mid-edit).');

            return ExitCode::ERROR;
        }

        if ($input->hasFlag('all')) {
            $output->json($data);

            return ExitCode::OK;
        }

        $unread = $store->unreadMessages($data);
        // --peek shows unread without consuming it (system:start uses it so the
        // agent's own inbox:read in the next boot step still sees the messages).
        $consume = ! $input->hasFlag('peek');

        if ($input->hasFlag('json')) {
            $payload = [
                'has_unread' => $unread !== [],
                'unread_count' => count($unread),
                'messages' => $unread,
            ];

            if ($unread !== [] && $consume) {
                $ids = array_column($unread, 'id');
                $store->markRead($ids);
                tether_prune_read(-1);
                $payload['auto_marked_read'] = $ids;
            }

            // Only supervisor reminders, and only when there are any: the rules
            // live in the boot docs, so repeating them on every call wastes tokens.
            $reminders = self::loadReminders();
            if ($reminders !== []) {
                $payload['reminders'] = $reminders;
            }
            $output->json($payload);

            return $unread === [] ? ExitCode::NOTHING : ExitCode::OK;
        }

        if ($unread === []) {
            $output->line('(no unread)');

            return ExitCode::NOTHING;
        }

        $ids = [];
        foreach ($unread as $message) {
            $line = $message['id']."\t".$message['text'];
            if (isset($message['image'])) {
                $line .= "\t[image: ".$message['image'].']';
            }
            $output->line($line);
            $ids[] = $message['id'];
        }

        $output->line('');
        if ($consume) {
            $store->markRead($ids);
            tether_prune_read(-1);
            $output->line('(auto-marked read: '.implode(', ', $ids).')');
        } else {
            $output->line('(peek: left unread)');
        }
        $reminders = self::loadReminders();
        if ($reminders !== []) {
            $output->line('');
            $output->line('REMINDERS: '.implode(' | ', $reminders));
        }

        return ExitCode::OK;
    }

    private static function loadReminders(): array
    {
        $path = tether_dir().'/runtime/reminders.json';
        if (! file_exists($path)) {
            return [];
        }
        $data = json_decode(file_get_contents($path), true);

        return is_array($data) ? $data : [];
    }
}
