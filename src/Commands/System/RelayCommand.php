<?php

namespace Tether\Commands\System;

use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;

/**
 * Relay a one-off message from THIS tether window into ANOTHER window's
 * channel (native port of the retired old/relay.php).
 *
 * Purpose: let the coach and coder hand each other short notes WITHOUT either
 * one touching the other's repo work. Delegation of actual work goes through
 * `tether task:add "[from coach] ..."`; this is the lightweight MESSAGE path
 * that complements it — mainly the coder returning a result to the coach,
 * but it works either direction.
 *
 * The message is appended (author = this window's TETHER_ROLE: coach|coder)
 * to the TARGET channel's user_communications under the SAME exclusive lock
 * the listener uses, so the target agent surfaces it as a normal unread
 * message on its next poll. No Telegram round-trip is needed for the agents
 * to see each other; pass --notify only if you also want a visible ping in
 * the group chat.
 *
 * Channel resolution (override-able via env):
 *   coach -> TETHER_COACH_CHANNEL  (default <tool folder>/coach_channel.json)
 *   coder -> TETHER_CODER_CHANNEL  (default <tool folder>/tether.json)
 */
final class RelayCommand extends Command
{
    public function name(): string
    {
        return 'system:relay';
    }

    public function description(): string
    {
        return "Relay a message into another window's channel (--to=coach|coder --text=... [--image=] [--notify] [--json]).";
    }

    public function usage(): string
    {
        return 'php .tether/tether system:relay --to=coach|coder --text="..." [--image=PATH] [--notify] [--json]';
    }

    public function handle(Input $input, Output $output): int
    {
        $json = $input->hasFlag('json');

        $fail = static function (string $message) use ($json, $output): int {
            if ($json) {
                $output->json(['ok' => false, 'error' => $message], false);
            } else {
                $output->error($message);
            }

            return ExitCode::ERROR;
        };

        $to = (string) $input->flag('to', '');
        $text = (string) $input->flag('text', '');
        $image = $input->flag('image');
        $image = ($image !== null && $image !== '') ? $image : null;

        if (! in_array($to, ['coach', 'coder'], true)) {
            return $fail('Usage: '.$this->usage());
        }
        if (trim($text) === '') {
            return $fail('A non-empty --text is required.');
        }
        if ($image !== null && ! is_file($image)) {
            return $fail("Image not found: {$image}");
        }

        // The sender's role becomes the message author so the recipient can
        // tell who addressed them (coach|coder). Supervisor/unknown collapse
        // to coder by default.
        $author = tether_role();
        if (! in_array($author, ['coach', 'coder'], true)) {
            $author = 'coder';
        }

        // A coach must not relay into its own channel, and vice versa — that
        // would be a note to self, not a hand-off. Guard the obvious mistake.
        if ($author === $to) {
            return $fail("Refusing to relay to your own role ({$to}); relay is for the OTHER window.");
        }

        $target = $to === 'coach'
            ? (tether_env('TETHER_COACH_CHANNEL') ?? tether_path('coach_channel.json'))
            : (tether_env('TETHER_CODER_CHANNEL') ?? tether_path('tether.json'));

        // Point the locked updater at the TARGET channel. Setting $_ENV is
        // what counts: tether_env() reads $_ENV first, and Dotenv safeLoad()
        // never overwrites an already-set key, so this override is stable for
        // this process.
        $_ENV['TETHER_CHANNEL_FILE'] = $target;
        putenv('TETHER_CHANNEL_FILE='.$target);

        if (! is_file(tether_channel())) {
            return $fail("Target channel does not exist: {$target} (is the {$to} window set up?)");
        }

        $id = 'relay-'.gmdate('YmdHis').'-'.random_int(1000, 9999);
        if (! tether_append_message($id, $text, $image, $author)) {
            return $fail('Failed to append the relayed message to the target channel.');
        }

        if ($input->hasFlag('notify')) {
            // Transparency ping from THIS window's bot (own role/credentials),
            // not the target's. Best-effort: a failed ping never fails the
            // relay itself.
            $tether = dirname(__DIR__, 3).'/tether';
            @exec('php '.escapeshellarg($tether).' notify:send --role='.escapeshellarg($author)
                .' --message='.escapeshellarg($text).' '.tether_null_redirect());
        }

        if ($json) {
            $output->json([
                'ok' => true,
                'id' => $id,
                'to' => $to,
                'author' => $author,
                'channel' => $target,
            ], false);
        } else {
            $output->line("Relayed to {$to} (as {$author}): {$text}");
        }

        return ExitCode::OK;
    }
}
