<?php

namespace Tether\Services\Telegram;

/**
 * Long-poll Telegram getUpdates and mirror incoming messages from the
 * configured chat into the channel's user_communications field. Native port
 * of the retired old/listen.php (the daemon behind `tether system:listen`).
 */
final class Listener
{
    public function __construct(
        private readonly string $token,
        private readonly string $chatId,
        private readonly string $role = 'coder',
    ) {}

    /**
     * One getUpdates batch.
     *
     * @return int number of messages written into the channel this batch
     */
    public function pollOnce(): int
    {
        $offset = $this->readOffset();
        $coachHandle = tether_coach_handle();

        $response = tether_telegram_call($this->token, 'getUpdates', [
            'offset' => $offset + 1,
            'timeout' => 30,
            // poll_answer lets a tapped poll vote flow back in as an answer; the
            // coder listener (role != coach) translates it into a channel message.
            'allowed_updates' => json_encode(['message', 'poll_answer']),
        ]);

        if ($response['status'] === 429) {
            $retryAfter = (int) ($response['body']['parameters']['retry_after'] ?? 5);
            tether_log("Rate limited. Sleeping {$retryAfter}s.");
            sleep(max(1, $retryAfter));

            return 0;
        }

        if (! $response['ok']) {
            tether_log('getUpdates non-2xx: HTTP '.$response['status']);

            return 0;
        }

        $updates = (array) ($response['body']['result'] ?? []);
        $written = 0;

        foreach ($updates as $update) {
            $updateId = (int) ($update['update_id'] ?? 0);

            // Poll votes: translate the chosen option back into the lettered
            // answer token and append it as a channel message. Only the coder
            // listener acts (the coach window does not own questions_for_user).
            if (isset($update['poll_answer']) && is_array($update['poll_answer'])) {
                if ($this->role !== 'coach' && tether_handle_poll_answer($update['poll_answer'])) {
                    $written++;
                }

                continue;
            }

            $message = $update['message'] ?? [];
            $messageChatId = (string) ($message['chat']['id'] ?? '');
            if ($messageChatId !== $this->chatId) {
                continue;
            }

            // Shared-group inbound routing (no-op in a private chat, where only
            // one bot is present). In a group the coder and coach bots both
            // receive every message, so split them: the coach listener acts
            // ONLY on messages addressed to the coach (@mention or reply-to-
            // coach), and the coder listener SKIPS those so a coding-test
            // screenshot never becomes a task.
            if (! tether_message_is_private_chat($message)) {
                $coachAddressed = tether_message_is_coach_addressed($message, $coachHandle);
                if ($this->role === 'coach' && ! $coachAddressed) {
                    continue;
                }
                if ($this->role !== 'coach' && $coachAddressed) {
                    continue;
                }
            }

            $imagePath = $this->extractImage($updateId, $message);

            // If this message carries no image of its own but REPLIES to an
            // image message, carry that referenced image forward. Telegram does
            // not resend the photo in the quoted reply, so without this the
            // agent loses the image the user is talking about.
            if ($imagePath === null
                && isset($message['reply_to_message'])
                && is_array($message['reply_to_message'])) {
                $imagePath = $this->extractImage($updateId, $message['reply_to_message']);
            }

            $text = $message['text'] ?? ($message['caption'] ?? null);

            if ($imagePath !== null) {
                $text = is_string($text) && $text !== '' ? $text : '[image]';
            }

            // Voice notes / audio: transcribe to text and tag it so the agent
            // knows it came from speech and must confirm the parsed task with
            // the human before creating it (see coder-polling.md "Voice
            // notes"). Also handle the common case where the user REPLIES to a
            // voice note (the audio then lives in reply_to_message).
            $audioSource = $message;
            $audioFromReply = false;
            $hasAudio = static fn (array $m): bool => isset($m['voice']) || isset($m['audio']) || isset($m['video_note']);
            if (! $hasAudio($message)
                && isset($message['reply_to_message'])
                && is_array($message['reply_to_message'])
                && $hasAudio($message['reply_to_message'])) {
                $audioSource = $message['reply_to_message'];
                $audioFromReply = true;
            }

            if ($hasAudio($audioSource)) {
                $transcript = tether_extract_voice($this->token, $updateId, $audioSource);
                if ($transcript !== null) {
                    $caption = is_string($text) && $text !== '' && $text !== '[image]' ? $text.' — ' : '';
                    $text = '[voice] '.$caption.$transcript;
                }
            }

            // Reply context: when the user replies to/quotes an EARLIER
            // message, fold a short summary of that quoted message into the
            // channel entry so the agent sees what is being referenced, e.g.
            // new text (in reply to: "old text"). Skip when the audio was
            // already pulled out of the reply above.
            if (! $audioFromReply
                && isset($message['reply_to_message'])
                && is_array($message['reply_to_message'])) {
                $context = tether_reply_context($this->token, $updateId, $message['reply_to_message']);
                if ($context !== null && is_string($text) && $text !== '' && $text !== '[image]') {
                    $text .= ' (in reply to: "'.$context.'")';
                } elseif ($context !== null && (! is_string($text) || $text === '' || $text === '[image]')) {
                    // Bare reply with no new text of its own.
                    $prefix = $text === '[image]' ? '[image] ' : '';
                    $text = $prefix.'(in reply to: "'.$context.'")';
                }
            }

            // Always surface the image's stored location in the message text
            // itself so the path is preserved in the channel (and visible to
            // the agent) even when the user later replies and Telegram omits
            // the original photo.
            if ($imagePath !== null && is_string($text) && ! str_contains($text, $imagePath)) {
                $text .= ' [image: '.$imagePath.']';
            }

            if (! is_string($text) || $text === '') {
                continue;
            }

            // Status commands (@tasks / @pending / @completed): reply
            // INSTANTLY straight from the listener — the human gets the
            // report even when the agent is busy, mid-task, or the window is
            // gone. @tasks = queue + completed today; @pending = queue only;
            // @completed = today's completed with results. Each task goes out
            // as its OWN message in the checklist style, after a one-line header. The command is NOT
            // written into the channel (it is a query, not an instruction),
            // so it never gates task starts or wakes the poll loop. Coach
            // windows do not own the task queue, so only the coder acts.
            $scope = $this->role !== 'coach' ? tether_status_command($text) : null;
            if ($scope !== null) {
                $notifier = new Notifier($this->token, $this->chatId);
                $sent = 0;
                foreach (tether_tasks_report_messages(null, null, null, $scope) as $reportMessage) {
                    if (! $notifier->sendTextChunks($reportMessage)) {
                        break;
                    }
                    $sent++;
                }
                tether_log("Answered @{$scope} command (update {$updateId}): {$sent} message(s).");

                continue;
            }

            if (tether_append_message((string) $updateId, $text, $imagePath)) {
                $written++;
                // A typed "Qn: x" answer resolves that question: remove it from
                // questions_for_user just like a tapped poll vote does. Coach
                // windows do not own questions, so only the coder listener acts.
                if ($this->role !== 'coach') {
                    tether_remove_questions_answered_by_text($text);
                }
            }
        }

        $this->writeOffset(self::nextOffset($offset, $updates));

        return $written;
    }

    /**
     * The offset to confirm: the highest update_id in THIS batch, not
     * max(stored, batch). After a week without updates Telegram restarts
     * update_id at a random (possibly lower) value; keeping the old higher
     * offset would re-deliver the same batch on every poll.
     *
     * @param  array<int,mixed>  $updates
     */
    public static function nextOffset(int $stored, array $updates): int
    {
        $ids = array_map(static fn ($u): int => (int) ($u['update_id'] ?? 0), $updates);

        return $ids === [] ? $stored : max($ids);
    }

    /**
     * If the message carries a photo or an image document, download the best
     * resolution into the inbox and return its local path. Otherwise null.
     *
     * @param  array<string,mixed>  $message
     */
    private function extractImage(int $updateId, array $message): ?string
    {
        $fileId = null;
        $ext = 'jpg';

        if (isset($message['photo']) && is_array($message['photo']) && $message['photo'] !== []) {
            // photo is an array of sizes ascending; the last is the largest.
            $largest = end($message['photo']);
            $fileId = $largest['file_id'] ?? null;
        } elseif (isset($message['document']['mime_type'])
            && str_starts_with((string) $message['document']['mime_type'], 'image/')) {
            $fileId = $message['document']['file_id'] ?? null;
            $name = (string) ($message['document']['file_name'] ?? '');
            if ($name !== '' && str_contains($name, '.')) {
                $ext = mb_strtolower(pathinfo($name, PATHINFO_EXTENSION));
            }
        }

        if (! is_string($fileId) || $fileId === '') {
            return null;
        }

        $filePath = tether_telegram_file_path($this->token, $fileId);
        if ($filePath === null) {
            tether_log("getFile failed for update {$updateId}.");

            return null;
        }

        if ($ext === 'jpg' && str_contains($filePath, '.')) {
            $ext = mb_strtolower(pathinfo($filePath, PATHINFO_EXTENSION)) ?: 'jpg';
        }

        $destination = tether_inbox_dir()."/{$updateId}.{$ext}";
        if (! tether_telegram_download($this->token, $filePath, $destination)) {
            tether_log("Download failed for update {$updateId}.");

            return null;
        }

        tether_log("Downloaded image for update {$updateId} -> {$destination}");

        // Return path relative to the project root so the path is valid
        // regardless of whether the listener runs inside Docker or on the host.
        return tether_path('inbox/'.$updateId.'.'.$ext);
    }

    private function readOffset(): int
    {
        $path = tether_offset_file();

        return is_file($path) ? (int) trim((string) file_get_contents($path)) : 0;
    }

    private function writeOffset(int $offset): void
    {
        file_put_contents(tether_offset_file(), (string) $offset);
    }
}
