<?php

namespace Tether\Services\Telegram;

/**
 * Build and send the tether Telegram notifications (native port of the
 * retired old/notify.php): the channel summary, custom messages, photo and
 * document sends, and the Telegram-limit-aware chunking they all share.
 */
final class Notifier
{
    // Telegram hard limits (confirmed against core.telegram.org Bot API,
    // 2026): a text message is max 4096 chars; a media (photo) caption is max
    // 1024 chars. Overflow must be split across additional messages rather
    // than truncated.
    public const TG_TEXT_MAX = 4096;

    public const TG_CAPTION_MAX = 1024;

    public function __construct(
        private readonly string $token,
        private readonly string $chatId,
    ) {}

    /**
     * Build a human-readable explanation for a failed Telegram send so the
     * error is actionable instead of opaque. Surfaces the API error_code/
     * description and, for the classic "chat not found" / "can't initiate
     * conversation" case, the exact fix: the user must press Start on this
     * bot once.
     *
     * @param  array{ok:bool,status:int,body:array<string,mixed>}|null  $failure
     */
    public function describeFailure(?array $failure, ?string $role): string
    {
        if (! is_array($failure)) {
            return '';
        }

        $code = $failure['body']['error_code'] ?? $failure['status'] ?? 0;
        $description = (string) ($failure['body']['description'] ?? '');
        $detail = " (HTTP {$code}".($description !== '' ? ": {$description}" : '').')';

        $needsStart = str_contains($description, 'chat not found')
            || str_contains($description, "can't initiate conversation")
            || str_contains($description, 'bot was blocked');

        if ($needsStart) {
            $who = $role === 'supervisor' ? 'the supervisor bot' : 'this bot';
            $detail .= " — open Telegram and press Start (or send any message) to {$who}, then retry. A bot cannot message you until you start a chat with it.";
        }

        return $detail;
    }

    /**
     * Split text into a head of at most $limit chars plus the remainder.
     * Prefers to break on the last newline before the limit so blocks stay
     * intact; falls back to a hard cut when a single line exceeds the limit.
     *
     * @return array{0:string,1:string} [head, tail]
     */
    public function splitAt(string $text, int $limit): array
    {
        if (mb_strlen($text) <= $limit) {
            return [$text, ''];
        }

        $head = mb_substr($text, 0, $limit);
        $breakpoint = mb_strrpos($head, "\n");
        // Only break on a newline if it leaves a reasonably full chunk (avoids
        // tiny captions when an early newline exists).
        if ($breakpoint !== false && $breakpoint >= (int) ($limit * 0.5)) {
            $head = mb_substr($text, 0, $breakpoint);
            $tail = mb_substr($text, $breakpoint + 1);
        } else {
            $tail = mb_substr($text, $limit);
        }

        return [rtrim($head), ltrim($tail)];
    }

    /**
     * Send $text as one or more Telegram messages, each within the 4096-char
     * text limit, splitting on newline boundaries. Returns false if any chunk
     * fails. When a chunk fails, the failing Telegram response is written to
     * $failure so callers can surface the real error_code/description.
     *
     * @param  array{ok:bool,status:int,body:array<string,mixed>}|null  $failure
     */
    public function sendTextChunks(string $text, ?array &$failure = null): bool
    {
        $remaining = trim($text);
        if ($remaining === '') {
            return true;
        }

        while ($remaining !== '') {
            [$chunk, $remaining] = $this->splitAt($remaining, self::TG_TEXT_MAX);
            if (trim($chunk) === '') {
                break;
            }
            $response = tether_telegram_call($this->token, 'sendMessage', [
                'chat_id' => $this->chatId,
                'text' => $chunk,
                'disable_web_page_preview' => 'true',
            ], 15);
            if (! $response['ok']) {
                $failure = $response;

                return false;
            }
        }

        return true;
    }

    /** Build the "Analysis:" block from agent_reasoning. Returns '' when empty. */
    public function reasoningBlock(mixed $reasoning): string
    {
        if (! is_array($reasoning) || $reasoning === []) {
            return '';
        }

        $lines = ['Analysis:'];
        foreach ($reasoning as $item) {
            if (is_string($item) && trim($item) !== '') {
                $lines[] = '- '.trim($item);
            }
        }

        return count($lines) > 1 ? implode("\n", $lines) : '';
    }

    /**
     * Build the "Tasks:" block. Shows BOTH the just-completed tasks (mentioned
     * so the user sees what was finished this cycle) and the active/pending
     * ones (what is next). The user asked that task status always ride along
     * in the Telegram message and that no requested task is ever lost.
     */
    public function tasksBlock(mixed $tasks): string
    {
        $tasks = tether_normalize_tasks($tasks);
        if ($tasks === []) {
            return '';
        }

        $completed = array_filter($tasks, static fn (array $t): bool => $t['status'] === 'completed');
        $active = array_filter(
            $tasks,
            static fn (array $t): bool => in_array($t['status'], ['working', 'analysing', 'pending'], true)
        );

        if ($completed === [] && $active === []) {
            return '';
        }

        $lines = ['Tasks:'];
        foreach ($completed as $task) {
            $lines[] = '- [done] '.$task['description'];
        }
        foreach ($active as $task) {
            $lines[] = '- ['.$task['status'].'] '.$task['description'];
        }

        return implode("\n", $lines);
    }

    /**
     * Build the shared message body (tasks, questions, next, analysis) used by
     * BOTH the text summary and the photo caption. Order puts Tasks +
     * Questions first so they survive Telegram's 1024-char caption cap; the
     * longer analysis trails.
     *
     * @param  array<string,mixed>  $data
     * @return array<int,string>
     */
    public function bodyLines(array $data): array
    {
        $lines = [];

        $tasksBlock = $this->tasksBlock($data['tasks'] ?? []);
        if ($tasksBlock !== '') {
            $lines[] = '';
            $lines[] = $tasksBlock;
        }

        $questions = $data['questions_for_user'] ?? [];
        if (is_array($questions) && $questions !== []) {
            // Questions already emitted as interactive polls are excluded from
            // the text block (the poll IS the question); everything else is
            // rendered as text so a question is never dropped.
            $pollDedup = [];
            foreach (tether_poll_state_load() as $meta) {
                if (isset($meta['dedup'])) {
                    $pollDedup[(string) $meta['dedup']] = true;
                }
            }

            $rows = [];
            foreach ($questions as $q) {
                // Render string-form questions too. A plain string used to be
                // silently dropped (only objects were handled), which made
                // questions vanish from Telegram. Never drop a question
                // because of its shape.
                if (is_string($q)) {
                    $text = trim($q);
                    if ($text !== '') {
                        $rows[] = $text;
                    }

                    continue;
                }
                if (! is_array($q)) {
                    continue;
                }
                // Skip questions that went out as a poll (id + asked_at dedup).
                $dedupKey = 'q:'.((string) ($q['id'] ?? '')).'@'.((string) ($q['asked_at'] ?? ''));
                $hasOptions = count(tether_question_options($q)) >= 2;
                if ($hasOptions && isset($pollDedup[$dedupKey])) {
                    continue;
                }
                $id = $q['id'] ?? '-';
                $question = $q['question'] ?? '';
                $rec = $q['recommendation'] ?? '';
                $rows[] = $rec !== '' ? "{$id}. {$question} (Rec: {$rec})" : "{$id}. {$question}";
            }

            if ($rows !== []) {
                $lines[] = '';
                $lines[] = 'Questions:';
                foreach ($rows as $row) {
                    $lines[] = $row;
                }
            }
        }

        $next = $data['next_actions'] ?? [];
        if (is_array($next) && $next !== []) {
            $lines[] = '';
            $lines[] = 'Next:';
            foreach ($next as $action) {
                if (is_string($action)) {
                    $lines[] = '- '.$action;
                }
            }
        }

        // Analysis last: it is often the longest block, so if a photo caption
        // gets truncated at 1024 chars the tasks/question survive.
        $reasoningBlock = $this->reasoningBlock($data['agent_reasoning'] ?? []);
        if ($reasoningBlock !== '') {
            $lines[] = '';
            $lines[] = $reasoningBlock;
        }

        return $lines;
    }

    /**
     * Append the full message body (tasks + questions + next + analysis) to a
     * custom text message so tasks/questions/reasoning are never dropped from
     * status sends. NOT used for photo/document sends — those carry only the
     * literal caption so images stay clean. Skips appending if the message
     * already carries these blocks.
     */
    public function appendSummary(string $caption): string
    {
        $data = tether_read();
        if ($data === null) {
            return $caption;
        }

        $body = trim(implode("\n", $this->bodyLines($data)));
        if ($body === '') {
            return $caption;
        }

        $alreadyHasBody = mb_stripos($caption, 'Tasks:') !== false
            || mb_stripos($caption, 'Questions:') !== false
            || mb_stripos($caption, 'Analysis:') !== false;

        if (! $alreadyHasBody) {
            $caption = trim($caption);
            $caption = $caption === '' ? $body : $caption."\n\n".$body;
        }

        return $caption;
    }

    /** The full channel summary ("Tether Update" + status + body blocks). */
    public function summarize(): string
    {
        $data = tether_read();
        if ($data === null) {
            return '';
        }

        $lines = ['Tether Update', 'Status: '.($data['status'] ?? 'unknown')];

        return implode("\n", array_merge($lines, $this->bodyLines($data)));
    }
}
