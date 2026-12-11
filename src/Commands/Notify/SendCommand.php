<?php

namespace Tether\Commands\Notify;

use RuntimeException;
use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;
use Tether\Services\Telegram\Notifier;
use Throwable;

/**
 * Send a short summary of the current channel (or a literal message) to the
 * configured Telegram chat (native port of the retired old/notify.php). Run
 * after every awaiting_user tether write.
 *
 * --role selects which Telegram bot token to send from (coder|supervisor).
 * When omitted it resolves from TETHER_ROLE (default coder).
 */
final class SendCommand extends Command
{
    public function name(): string
    {
        return 'notify:send';
    }

    public function description(): string
    {
        return 'Send a Telegram summary/message (--message=, --photo=, --document=, --role=).';
    }

    public function usage(): string
    {
        return 'php .tether/tether notify:send "message text" [--photo=PATH|--document=PATH] [--role=coder|supervisor]';
    }

    public function handle(Input $input, Output $output): int
    {
        $role = $input->flag('role');
        $role = ($role !== null && $role !== '') ? $role : null;

        try {
            ['bot_token' => $token, 'chat_id' => $chatId] = tether_telegram_credentials($role);
        } catch (RuntimeException $e) {
            $output->error($e->getMessage());

            return ExitCode::ERROR;
        }

        $notifier = new Notifier($token, $chatId);

        // Accept message as positional arg OR --message flag (positional preferred)
        $positionalMsg = implode(' ', $input->positionals());
        $flagMsg = (string) $input->flag('message', '');
        $message = $positionalMsg !== '' ? $positionalMsg : $flagMsg;
        $hasMessage = $message !== '';

        // Emit any option-bearing questions as interactive Telegram polls
        // (deduped by question id + asked_at). Skipped for document mode (pure
        // deliverables). The text/photo summary then omits questions that
        // became polls. Safe no-op when there are no such questions.
        if (! $input->hasFlag('document')) {
            tether_send_question_polls($role);
        }

        // Document mode: send a file (e.g. a full-resolution screenshot)
        // uncompressed. Telegram does not recompress/downscale documents, so
        // this preserves quality. The caption carries ONLY the literal
        // --message (no tasks/analysis appended) so "send all one by one"
        // stays clean — these are deliverables, not status pings.
        if ($input->hasFlag('document')) {
            $document = (string) $input->flag('document', '');
            [$cap, $rest] = $notifier->splitAt($message, Notifier::TG_CAPTION_MAX);
            try {
                $response = tether_telegram_send_document($token, $chatId, $document, $cap);
                if (! $response['ok']) {
                    $output->error('Telegram returned HTTP '.$response['status']);

                    return ExitCode::ERROR;
                }
                $followupFailure = null;
                if (trim($rest) !== '' && ! $notifier->sendTextChunks($rest, $followupFailure)) {
                    $output->error('Telegram document sent, but follow-up text failed.'.$notifier->describeFailure($followupFailure, $role));

                    return ExitCode::ERROR;
                }
                $output->line('Telegram document sent.');

                return ExitCode::OK;
            } catch (Throwable $e) {
                $output->error('Send failed: '.$e->getMessage());

                return ExitCode::ERROR;
            }
        }

        // Photo mode: send an image (e.g. a screenshot the agent took) with a
        // clean caption. The caption carries ONLY the literal --message — the
        // user asked that photos describe what the image shows and never get
        // the Tasks/Next/Analysis blocks appended (those belong to the text
        // summary sends). Callers must pass a descriptive --message.
        if ($input->hasFlag('photo')) {
            $photo = (string) $input->flag('photo', '');
            // The caption is capped at 1024 chars; anything beyond is sent as
            // follow-up text message(s) so the tail is never cut off.
            [$cap, $rest] = $notifier->splitAt($message, Notifier::TG_CAPTION_MAX);
            try {
                $response = tether_telegram_send_photo($token, $chatId, $photo, $cap);
                if (! $response['ok']) {
                    $output->error('Telegram returned HTTP '.$response['status']);

                    return ExitCode::ERROR;
                }
                $followupFailure = null;
                if (trim($rest) !== '' && ! $notifier->sendTextChunks($rest, $followupFailure)) {
                    $output->error('Telegram photo sent, but follow-up text failed.'.$notifier->describeFailure($followupFailure, $role));

                    return ExitCode::ERROR;
                }
                $output->line('Telegram photo sent.');

                return ExitCode::OK;
            } catch (Throwable $e) {
                $output->error('Send failed: '.$e->getMessage());

                return ExitCode::ERROR;
            }
        }

        // For a custom --message, append the tasks/questions/next/analysis
        // summary (same as photo mode) so an open question is NEVER dropped
        // from a Telegram text send.
        $text = $hasMessage ? $notifier->appendSummary($message) : $notifier->summarize();

        if (trim($text) === '') {
            $output->line('Nothing to send.');

            return ExitCode::OK;
        }

        try {
            $failure = null;
            if ($notifier->sendTextChunks($text, $failure)) {
                $output->line('Telegram notification sent.');

                return ExitCode::OK;
            }

            $output->error('Telegram sendMessage failed.'.$notifier->describeFailure($failure, $role));

            return ExitCode::ERROR;
        } catch (Throwable $e) {
            $output->error('Request failed: '.$e->getMessage());

            return ExitCode::ERROR;
        }
    }
}
