<?php

namespace Tether\Services\Agent;

/**
 * Auto-answer daemon for the dual-agent tether (stand-in supervisor), native
 * port of the retired old/answer.php.
 *
 * Watches `questions_for_user` in the channel and, for every still-open
 * question, posts a canned supervisor answer so the coder is never left
 * blocked waiting on a human who has stepped away. Each pass:
 *
 *   1. Re-reads the channel.
 *   2. Stands down for the current pass if a HUMAN message is still unread —
 *      a real human reply always wins, so we never clobber it.
 *   3. For every open (not-yet-supervisor-answered) question, atomically:
 *        - appends an author=supervisor UNREAD message to user_communications
 *          (question restated human-readably + the canned "research the
 *          project / read CODING_RULES.md / apply the solution" instruction),
 *        - REMOVES that question from questions_for_user (so it is never
 *          answered twice and the coder simply moves on next tick).
 *   4. Stamps the supervisor heartbeat.
 *
 * The message is prefixed "[supervisor answer to Q<id>]" so the coder
 * consumes it through its existing supervisor-answer path exactly like any
 * other reply.
 */
final class AutoResponder
{
    public const DEFAULT_INTERVAL = 20;

    /** The canned instruction appended after the restated question. */
    public function cannedInstruction(): string
    {
        return 'Please research the project, look for patterns, and read CODING_RULES.md '
            .'to find the solution and apply that solution.';
    }

    /**
     * Build the supervisor answer text for one question, human-readable (the
     * raw JSON dump was hard to read): restate the
     * question, list the options, name the best option (the coder's own
     * recommendation when present), then the canned instruction.
     *
     * @param  array<string,mixed>  $question
     */
    public function buildText(array $question): string
    {
        $lines = ['Question: '.trim((string) ($question['question'] ?? ''))];

        $options = $question['options'] ?? null;
        if (is_array($options) && $options !== []) {
            $lines[] = '';
            $lines[] = 'Options:';
            foreach ($options as $option) {
                $lines[] = '  '.trim((string) $option);
            }
        }

        $recommendation = trim((string) ($question['recommendation'] ?? ''));
        $lines[] = '';
        $lines[] = $recommendation !== ''
            ? 'Best option: '.$recommendation
            : 'Best option: use your own recommendation/judgement.';

        return implode("\n", $lines)."\n\n".$this->cannedInstruction();
    }

    /**
     * Answer ONE question and remove it, atomically under the channel lock.
     * Appends an author=supervisor UNREAD message and drops the question from
     * questions_for_user in the same write. Returns the appended message id,
     * or null when the question was gone / a human message is unread (stand
     * down).
     */
    public function answerAndRemove(string $questionId): ?string
    {
        $messageId = null;

        tether_mutate_locked(function (array $data) use ($questionId, &$messageId): array {
            // A fresh unread human message always wins — stand down this pass.
            if (tether_has_unread_human($data)) {
                return $data;
            }

            $questions = tether_normalize_questions($data['questions_for_user'] ?? []);
            $target = null;
            $remaining = [];
            foreach ($questions as $question) {
                if ($target === null && (string) $question['id'] === $questionId) {
                    $target = $question;

                    continue; // drop it from the channel
                }
                $remaining[] = $question;
            }

            if ($target === null) {
                return $data; // already handled by someone else
            }

            $now = gmdate('c');
            $text = '[supervisor answer to Q'.$questionId.'] '.$this->buildText($target);

            $messages = tether_normalize_messages($data['user_communications'] ?? []);
            $messageId = 'sup-'.mb_substr(sha1($questionId.$now), 0, 10);
            $messages[] = [
                'id' => $messageId,
                'text' => $text,
                'received_at' => $now,
                'read' => false,
                'author' => 'supervisor',
            ];
            if (count($messages) > TETHER_MAX_MESSAGES) {
                $messages = array_slice($messages, -TETHER_MAX_MESSAGES);
            }

            $data['user_communications'] = array_values($messages);
            $data['questions_for_user'] = array_values($remaining);

            return $data;
        });

        return $messageId;
    }

    /**
     * One pass: answer + remove every open question. Returns the number
     * answered. A negative return signals the channel was missing/unparseable.
     */
    public function runOnce(): int
    {
        $data = tether_read();
        if ($data === null) {
            return -1;
        }

        tether_heartbeat('supervisor');

        // Stand down entirely while a human message is unread (they always win).
        if (tether_has_unread_human($data)) {
            return 0;
        }

        $answered = 0;
        foreach (tether_normalize_questions($data['questions_for_user'] ?? []) as $question) {
            if ($question['answered_by'] === 'supervisor') {
                continue; // defensive: already supervisor-answered, will be removed
            }
            $qid = (string) $question['id'];
            if ($qid === '') {
                continue;
            }
            $messageId = $this->answerAndRemove($qid);
            if ($messageId !== null) {
                $answered++;
                fwrite(STDOUT, '['.gmdate('H:i:s').'] answered + removed Q'.$qid.' -> '.$messageId.PHP_EOL);
            }
        }

        return $answered;
    }
}
