<?php

namespace Tether\Commands\Human;

use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;
use Tether\Services\Channel\ChannelStore;

/**
 * Lets the human talk to the agent from the terminal instead of Telegram.
 * Appends to user_communications via the SAME primitive the Telegram listener
 * uses, so the message is structurally identical (picked up by inbox:read and
 * the poll loop exactly like a Telegram message).
 */
final class MessageCommand extends Command
{
    public function name(): string
    {
        return 'human:message';
    }

    public function description(): string
    {
        return 'Inject a human message into the channel from the terminal (same shape as a Telegram message).';
    }

    public function usage(): string
    {
        return 'php .tether/tether human:message "your message" [--image=/abs/path.png]';
    }

    public function handle(Input $input, Output $output): int
    {
        $text = trim(implode(' ', $input->positionals()));
        if ($text === '') {
            $output->error('No message given. '.$this->usage());

            return ExitCode::ERROR;
        }

        $image = $input->flag('image');
        if ($image !== null && $image !== '' && ! is_file($image)) {
            $output->error("Image not found: {$image}");

            return ExitCode::ERROR;
        }

        // "cli-" prefix keeps these ids distinct from Telegram update_ids while
        // reusing the same dedup-by-id behavior.
        $id = 'cli-'.gmdate('YmdHis').'-'.substr(bin2hex(random_bytes(4)), 0, 6);

        $store = new ChannelStore;
        if (! $store->appendMessage($id, $text, $image === '' ? null : $image)) {
            $output->error('Could not write the message (channel locked or unparseable).');

            return ExitCode::ERROR;
        }

        $output->line("Message queued as {$id} (author human, unread). The agent will pick it up on its next poll cycle.");

        return ExitCode::OK;
    }
}
