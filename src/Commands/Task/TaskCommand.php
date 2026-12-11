<?php

namespace Tether\Commands\Task;

use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;

/**
 * task:list / task:add / task:start / task:set / task:complete / task:resolve.
 * One class registered per subcommand. Native port of the retired
 * old/task.php: manages the tether task queue (the channel's `tasks` array).
 *
 * Model:
 *   - Each task: { id, description, status, started_at, ended_at }
 *   - status: pending -> analysing -> working -> completed
 *   - Only ONE task may be active (analysing|working) at a time.
 *   - A task may not START while another is active OR a communication is open
 *     (status awaiting_user, or any unread user message). Override with
 *     --force.
 *   - `complete` stamps ended_at, appends the task to finished_tasks.json
 *     (audit log of what was done), and removes it from the channel.
 *   - `resolve` folds the answers to that task's linked questions_for_user
 *     entries (matched by their `task_id`) into the task's `recommendations`
 *     (a new round is appended, so later clarification rounds accumulate),
 *     then clears those questions.
 *
 * Batch notes: ids may be passed comma-separated (id1,id2) and/or as separate
 * args; `set`/`complete` apply to every id given in a single atomic write.
 *
 * Exit codes: 0 ok, 1 usage/error, 3 blocked by active task, 4 blocked by
 * open communication (see TaskExitCode).
 */
final class TaskCommand extends Command
{
    private const DESCRIPTIONS = [
        'list' => 'Show the task queue with statuses and prior Q&A recommendations.',
        'add' => 'Enqueue one or more tasks ("desc" "desc2" ...). Prints ids.',
        'start' => 'Start a task (gates: one active task, no open communication). [--status=analysing] [--force]',
        'set' => 'Atomically set status on one or more tasks. <id[,id2]> <status> [--force]',
        'complete' => 'Complete tasks: stamp, log to finished_tasks.json, remove. [--result="..."]',
        'resolve' => 'Fold question answers into a task\'s recommendations. <id> --answers=\'{"qid":"..."}\'',
    ];

    private bool $json = false;

    public function __construct(private readonly string $subcommand) {}

    public function name(): string
    {
        return 'task:'.$this->subcommand;
    }

    public function description(): string
    {
        return self::DESCRIPTIONS[$this->subcommand];
    }

    public function usage(): string
    {
        return "php .tether/tether task:{$this->subcommand} [args] [--no-notify] [--json]";
    }

    public function handle(Input $input, Output $output): int
    {
        $force = $input->hasFlag('force');
        // Task-change Telegram pings are ON by default (critical follow-up
        // feature); pass --no-notify to suppress for a given call.
        $noNotify = $input->hasFlag('no-notify');
        // --json emits a single self-describing JSON object ({"ok":bool,...})
        // on STDOUT instead of the human text.
        $this->json = $input->hasFlag('json');

        return match ($this->subcommand) {
            'list' => $this->cmdList($output),
            'add' => $this->cmdAdd($input->positionals(), $output),
            'start' => $this->cmdStart(
                $input->positional(0, '') ?? '',
                (string) $input->flag('status', 'working'),
                $force,
                $output,
            ),
            'set' => $this->cmdSet($input->positionals(), $force, $output),
            'complete' => $this->cmdComplete($input->positionals(), (string) $input->flag('result', ''), $output),
            'resolve' => $this->cmdResolve(
                $input->positional(0, '') ?? '',
                (string) $input->flag('answers', ''),
                $output,
            ),
            default => $this->fail($output, "Unknown command: {$this->subcommand}"),
        };
    }

    private function fail(Output $output, string $message, int $code = ExitCode::ERROR): int
    {
        if ($this->json) {
            $output->json(['ok' => false, 'error' => $message, 'code' => $code], false);
        } else {
            $output->error($message);
        }

        return $code;
    }

    /** @param array<string,mixed> $payload */
    private function emitOk(Output $output, array $payload): int
    {
        $output->json(['ok' => true] + $payload);

        return ExitCode::OK;
    }

    /**
     * Expand a list of positional args into a flat, de-duplicated id list.
     * Each arg may itself be a comma-separated list, so both `id1 id2` and
     * `id1,id2` work.
     *
     * @param  array<int,string>  $args
     * @return array<int,string>
     */
    private function expandIds(array $args): array
    {
        $ids = [];
        foreach ($args as $arg) {
            foreach (explode(',', (string) $arg) as $part) {
                $part = trim($part);
                if ($part !== '') {
                    $ids[] = $part;
                }
            }
        }

        return array_values(array_unique($ids));
    }

    /**
     * Announce a set of task ids at a given status to Telegram (deduped).
     * Looks up each id's description from the live channel.
     *
     * The per-task checklist is edited IN PLACE (one message per task), so a
     * status change is a low-noise edit, never a new message. We therefore
     * always update it on a transition regardless of --no-notify, otherwise a
     * finished task would show stale.
     *
     * @param  array<int,string>  $ids
     */
    private function announceTaskIds(array $ids, string $status): void
    {
        if ($ids === []) {
            return;
        }
        $data = tether_read();
        if ($data === null) {
            return;
        }
        $byId = [];
        foreach (tether_normalize_tasks($data['tasks'] ?? []) as $task) {
            $byId[$task['id']] = $task['description'];
        }
        $events = [];
        foreach ($ids as $id) {
            if (isset($byId[$id])) {
                $events[] = ['id' => $id, 'description' => $byId[$id], 'status' => $status];
            }
        }
        tether_task_announce($events);
    }

    /**
     * Render a task's recommendations rounds as indented lines (human output).
     *
     * @param  list<mixed>  $recommendations
     */
    private function formatRecommendations(array $recommendations): string
    {
        if ($recommendations === []) {
            return '';
        }
        $out = '';
        foreach ($recommendations as $r => $round) {
            $items = (is_array($round) && isset($round['items']) && is_array($round['items'])) ? $round['items'] : (is_array($round) ? $round : []);
            $out .= '    recommendations (round '.($r + 1)."):\n";
            foreach ($items as $item) {
                if (! is_array($item)) {
                    continue;
                }
                $q = (string) ($item['question'] ?? '');
                $a = (string) ($item['answer'] ?? '');
                $id = (string) ($item['id'] ?? '');
                $out .= '      - Q'.$id.': '.$a.($q !== '' ? '   ['.$q.']' : '')."\n";
            }
        }

        return $out;
    }

    private function cmdList(Output $output): int
    {
        $data = tether_read();
        if ($data === null) {
            return $this->fail($output, 'Channel missing or unparseable.');
        }
        $tasks = tether_normalize_tasks($data['tasks'] ?? []);
        $active = tether_active_task($tasks);

        if ($this->json) {
            return $this->emitOk($output, [
                'tasks' => $tasks,
                'active' => $active['id'] ?? null,
                'comm_open' => tether_communication_open($data),
            ]);
        }

        if ($tasks === []) {
            $output->line('(no tasks)');

            return ExitCode::OK;
        }
        foreach ($tasks as $task) {
            $marker = ($active !== null && $task['id'] === $active['id']) ? '*' : ' ';
            $output->line(sprintf('%s [%s] %-9s %s', $marker, $task['id'], $task['status'], $task['description']));
            $recs = $this->formatRecommendations($task['recommendations'] ?? []);
            if ($recs !== '') {
                fwrite(STDOUT, $recs);
            }
        }
        if (tether_communication_open($data)) {
            $output->line('(communication open: new tasks gated)');
        }

        return ExitCode::OK;
    }

    /**
     * Add one or more tasks in a single write. Each positional arg is a
     * description.
     *
     * @param  array<int,string>  $descriptions
     */
    private function cmdAdd(array $descriptions, Output $output): int
    {
        $descriptions = array_values(array_filter(array_map('trim', $descriptions), static fn (string $d): bool => $d !== ''));
        if ($descriptions === []) {
            return $this->fail($output, 'Usage: tether task:add "description" ["description2" ...]');
        }

        // Pre-generate ids so we can report them after the locked write.
        $new = [];
        foreach ($descriptions as $description) {
            $new[] = ['id' => tether_new_task_id($description), 'description' => $description];
        }

        $ok = tether_mutate_locked(function (array $data) use ($new): array {
            $tasks = tether_normalize_tasks($data['tasks'] ?? []);
            foreach ($new as $entry) {
                $tasks[] = [
                    'id' => $entry['id'],
                    'description' => $entry['description'],
                    'status' => 'pending',
                    'started_at' => null,
                    'ended_at' => null,
                    'recommendations' => [],
                ];
            }
            $data['tasks'] = array_values($tasks);

            return $data;
        });

        if (! $ok) {
            return $this->fail($output, 'Failed to add task(s).');
        }

        // Always send each task's own checklist message on add (delivery style
        // "a"). In-place edits keep it current later, so --no-notify does not
        // suppress it.
        $events = array_map(
            static fn (array $e): array => ['id' => $e['id'], 'description' => $e['description'], 'status' => 'pending'],
            $new
        );
        tether_task_announce($events);

        $ids = array_map(static fn (array $e): string => $e['id'], $new);
        if ($this->json) {
            return $this->emitOk($output, ['ids' => $ids, 'message' => 'Added '.count($ids).' task(s): '.implode(', ', $ids)]);
        }
        foreach ($new as $entry) {
            $output->line("Added {$entry['id']} (pending): {$entry['description']}");
        }

        return ExitCode::OK;
    }

    private function cmdStart(string $id, string $status, bool $force, Output $output): int
    {
        if ($id === '') {
            return $this->fail($output, 'Usage: tether task:start <id> [--status=working|analysing] [--force]');
        }
        if (! in_array($status, TETHER_ACTIVE_TASK_STATUSES, true)) {
            return $this->fail($output, 'start --status must be analysing or working.');
        }

        $result = ['code' => 0, 'msg' => ''];
        $ok = tether_mutate_locked(function (array $data) use ($id, $status, $force, &$result): array {
            $tasks = tether_normalize_tasks($data['tasks'] ?? []);

            if (! $force && tether_communication_open($data)) {
                $result = ['code' => TaskExitCode::BLOCKED_OPEN_COMMUNICATION, 'msg' => 'Blocked: a communication is open (awaiting_user or unread message). Resolve it or use --force.'];

                return $data;
            }

            $active = tether_active_task($tasks);
            if (! $force && $active !== null && $active['id'] !== $id) {
                $result = ['code' => TaskExitCode::BLOCKED_ACTIVE_TASK, 'msg' => "Blocked: task {$active['id']} is already {$active['status']}. Finish it or use --force."];

                return $data;
            }

            $found = false;
            foreach ($tasks as &$task) {
                if ($task['id'] === $id) {
                    $task['status'] = $status;
                    $task['started_at'] = $task['started_at'] ?? gmdate('c');
                    $task['ended_at'] = null;
                    $found = true;
                }
            }
            unset($task);

            if (! $found) {
                $result = ['code' => ExitCode::ERROR, 'msg' => "No task with id {$id}."];

                return $data;
            }

            $data['tasks'] = array_values($tasks);
            $result['msg'] = "Task {$id} -> {$status}.";

            return $data;
        });

        if (! $ok && $result['code'] === 0) {
            return $this->fail($output, 'Failed to start task.');
        }
        if ($result['code'] !== 0) {
            return $this->fail($output, $result['msg'], $result['code']);
        }

        $this->announceTaskIds([$id], $status);

        // Surface the task's accumulated Q&A recommendations on start so the
        // agent works with full prior context (the human's directive: "when
        // task is started the agent should be aware of these data").
        $recsText = '';
        $startData = tether_read();
        if ($startData !== null) {
            foreach (tether_normalize_tasks($startData['tasks'] ?? []) as $t) {
                if ($t['id'] === $id) {
                    $recsText = $this->formatRecommendations($t['recommendations'] ?? []);
                    break;
                }
            }
        }

        if ($this->json) {
            return $this->emitOk($output, ['ids' => [$id], 'status' => $status, 'message' => $result['msg'], 'recommendations_text' => $recsText]);
        }
        $output->line($result['msg']);
        if ($recsText !== '') {
            fwrite(STDOUT, $recsText);
        }

        return ExitCode::OK;
    }

    /**
     * Set the status of one or more tasks in a single atomic write. The LAST
     * positional arg is the status; every earlier arg is an id
     * (comma-expandable).
     *
     * @param  array<int,string>  $positional
     */
    private function cmdSet(array $positional, bool $force, Output $output): int
    {
        if (count($positional) < 2) {
            return $this->fail($output, 'Usage: tether task:set <id[,id2,...]> [<id3> ...] <status>');
        }
        $status = (string) array_pop($positional);
        $ids = $this->expandIds($positional);

        if ($ids === [] || $status === '') {
            return $this->fail($output, 'Usage: tether task:set <id[,id2,...]> [<id3> ...] <status>');
        }
        if (! in_array($status, TETHER_TASK_STATUSES, true)) {
            return $this->fail($output, 'status must be one of: '.implode(', ', TETHER_TASK_STATUSES));
        }
        // Activating more than one task at once would violate the
        // single-active invariant; require --force for that explicitly.
        if (! $force && in_array($status, TETHER_ACTIVE_TASK_STATUSES, true) && count($ids) > 1) {
            return $this->fail($output, 'Refusing to set multiple tasks active at once (single-active invariant). Use --force.');
        }

        $result = ['code' => 0, 'msg' => ''];
        $ok = tether_mutate_locked(function (array $data) use ($ids, $status, $force, &$result): array {
            $tasks = tether_normalize_tasks($data['tasks'] ?? []);
            $active = tether_active_task($tasks);

            if (! $force && in_array($status, TETHER_ACTIVE_TASK_STATUSES, true) && $active !== null && ! in_array($active['id'], $ids, true)) {
                $result = ['code' => TaskExitCode::BLOCKED_ACTIVE_TASK, 'msg' => "Blocked: task {$active['id']} is already {$active['status']}. Use --force."];

                return $data;
            }

            $found = [];
            foreach ($tasks as &$task) {
                if (in_array($task['id'], $ids, true)) {
                    $task['status'] = $status;
                    if (in_array($status, TETHER_ACTIVE_TASK_STATUSES, true)) {
                        $task['started_at'] = $task['started_at'] ?? gmdate('c');
                    }
                    $found[] = $task['id'];
                }
            }
            unset($task);

            $missing = array_diff($ids, $found);
            if ($missing !== []) {
                $result = ['code' => ExitCode::ERROR, 'msg' => 'No task with id: '.implode(', ', $missing)];

                return $data;
            }

            $data['tasks'] = array_values($tasks);
            $result['msg'] = 'Set '.implode(', ', $found)." -> {$status}.";

            return $data;
        });

        if (! $ok && $result['code'] === 0) {
            return $this->fail($output, 'Failed to set status.');
        }
        if ($result['code'] !== 0) {
            return $this->fail($output, $result['msg'], $result['code']);
        }

        $this->announceTaskIds($ids, $status);

        if ($this->json) {
            return $this->emitOk($output, ['ids' => $ids, 'status' => $status, 'message' => $result['msg']]);
        }
        $output->line($result['msg']);

        return ExitCode::OK;
    }

    /**
     * Complete one or more tasks in a single atomic write: stamp ended_at,
     * drop them from the live channel, and append each to
     * finished_tasks.json. The same --result note is recorded for every id in
     * the batch.
     *
     * @param  array<int,string>  $positional
     */
    private function cmdComplete(array $positional, string $result, Output $output): int
    {
        $ids = $this->expandIds($positional);
        if ($ids === []) {
            return $this->fail($output, 'Usage: tether task:complete <id[,id2,...]> [<id3> ...] [--result="what was done"]');
        }

        $captured = [];
        $ok = tether_mutate_locked(function (array $data) use ($ids, $result, &$captured): array {
            $tasks = tether_normalize_tasks($data['tasks'] ?? []);
            $kept = [];
            foreach ($tasks as $task) {
                if (in_array($task['id'], $ids, true)) {
                    $ended = gmdate('c');
                    $task['status'] = 'completed';
                    $task['started_at'] = $task['started_at'] ?? $ended;
                    $task['ended_at'] = $ended;
                    $captured[] = $task + ['result' => $result, 'completed_at' => $ended];

                    continue; // drop from the live channel
                }
                $kept[] = $task;
            }
            $data['tasks'] = array_values($kept);

            return $data;
        });

        if (! $ok) {
            return $this->fail($output, 'Failed to update channel.');
        }
        if ($captured === []) {
            return $this->fail($output, 'No task with id: '.implode(', ', $ids));
        }

        $completedIds = array_map(static fn (array $t): string => $t['id'], $captured);
        $missing = array_diff($ids, $completedIds);

        foreach ($captured as $task) {
            if (! tether_finished_append($task)) {
                return $this->fail($output, "Task removed from channel but FAILED to write finished log for {$task['id']}.");
            }
        }

        $output->line('Completed '.implode(', ', $completedIds).'; logged to finished_tasks.json and removed from channel.');
        if ($missing !== []) {
            $output->line('Warning: no task found for: '.implode(', ', $missing));
        }

        // Standing rule (per human): commit after EVERY task finishes so each
        // unit of work is captured atomically. Reminder only - the coder
        // writes the commit with a proper conventional message (no trailers);
        // the script never auto-commits.
        $output->line("REMINDER: commit this task's changes now (git add -A && git commit -m \"<type>: ...\"), then start the next task.");

        // Surface any user messages that arrived WHILE this task was running,
        // so the coder notices a new instruction/redirect before picking up
        // the next task. This is a read-only heads-up: it does NOT mark
        // anything read (the coder still consumes them via inbox:read and
        // marks them via inbox:mark-read).
        $channel = tether_read();
        if (is_array($channel)) {
            $unread = array_values(array_filter(
                tether_normalize_messages($channel['user_communications'] ?? []),
                static fn (array $m): bool => $m['read'] === false,
            ));
            if ($unread !== []) {
                $output->line('');
                $output->line('UNREAD MESSAGES ('.count($unread).' - arrived while you worked; NOT marked read):');
                foreach ($unread as $m) {
                    $line = '  ['.$m['author'].'] '.$m['id'].': '.str_replace(["\r", "\n"], ' ', $m['text']);
                    if (isset($m['image'])) {
                        $line .= ' (image: '.$m['image'].')';
                    }
                    $output->line($line);
                }
                $output->line('Handle these BEFORE the next task; mark read via tether inbox:mark-read <ids>.');
            }
        }

        // Always tick the task's own checklist message on completion (an
        // in-place edit, not a new message), so a finished task is never left
        // showing stale. Completed tasks are removed from the channel, so
        // build events from the captured records (which still hold the
        // descriptions). The --result note rides along so the ticked message
        // tells the human WHAT was done.
        $events = array_map(
            static fn (array $t): array => [
                'id' => (string) $t['id'],
                'description' => (string) $t['description'],
                'status' => 'completed',
                'result' => (string) ($t['result'] ?? ''),
            ],
            $captured
        );
        tether_task_announce($events);

        return ExitCode::OK;
    }

    /**
     * Fold the answers to a task's linked questions into its
     * `recommendations` and clear those questions. Answers are a JSON map of
     * {questionId: answerText}. Only questions whose `task_id` matches
     * $taskId AND whose id is present in the answers map are resolved; a NEW
     * round (array of {id, question, recommendation, answer, answered_at})
     * is appended to the task so later clarification rounds accumulate
     * instead of overwriting earlier ones.
     */
    private function cmdResolve(string $taskId, string $answersJson, Output $output): int
    {
        if ($taskId === '') {
            return $this->fail($output, 'Usage: tether task:resolve <id> --answers=\'{"<qid>":"<answer>"}\'');
        }
        $answers = json_decode($answersJson === '' ? '{}' : $answersJson, true);
        if (! is_array($answers) || $answers === []) {
            return $this->fail($output, 'resolve needs --answers=\'{"<qid>":"<answer>"}\' (non-empty JSON object).');
        }
        // Normalize keys to strings so numeric question ids match.
        $answerMap = [];
        foreach ($answers as $qid => $ans) {
            $answerMap[(string) $qid] = is_string($ans) ? $ans : json_encode($ans, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
        }

        $result = ['code' => 0, 'msg' => '', 'resolved' => [], 'round' => []];
        $ok = tether_mutate_locked(function (array $data) use ($taskId, $answerMap, &$result): array {
            $tasks = tether_normalize_tasks($data['tasks'] ?? []);
            $taskIdx = null;
            foreach ($tasks as $i => $task) {
                if ($task['id'] === $taskId) {
                    $taskIdx = $i;
                    break;
                }
            }
            if ($taskIdx === null) {
                $result = ['code' => ExitCode::ERROR, 'msg' => "No task with id {$taskId}.", 'resolved' => [], 'round' => []];

                return $data;
            }

            $questions = tether_normalize_questions($data['questions_for_user'] ?? []);
            $round = [];
            $resolvedIds = [];
            $kept = [];
            foreach ($questions as $question) {
                $qid = (string) ($question['id'] ?? '');
                $linked = (string) ($question['task_id'] ?? '');
                if ($linked === $taskId && $qid !== '' && array_key_exists($qid, $answerMap)) {
                    $round[] = [
                        'id' => $qid,
                        'question' => (string) ($question['question'] ?? ''),
                        'recommendation' => (string) ($question['recommendation'] ?? ''),
                        'answer' => $answerMap[$qid],
                        'answered_at' => gmdate('c'),
                    ];
                    $resolvedIds[] = $qid;

                    continue; // clear this question
                }
                $kept[] = $question;
            }

            if ($round === []) {
                $result = ['code' => ExitCode::ERROR, 'msg' => "No questions linked to {$taskId} matched the given answer ids.", 'resolved' => [], 'round' => []];

                return $data;
            }

            $tasks[$taskIdx]['recommendations'][] = [
                'resolved_at' => gmdate('c'),
                'items' => $round,
            ];
            $data['tasks'] = array_values($tasks);
            $data['questions_for_user'] = array_values($kept);

            $result = [
                'code' => 0,
                'msg' => 'Folded '.count($round)." answer(s) into {$taskId} and cleared them.",
                'resolved' => $resolvedIds,
                'round' => $round,
            ];

            return $data;
        });

        if (! $ok && $result['code'] === 0) {
            return $this->fail($output, 'Failed to resolve questions.');
        }
        if ($result['code'] !== 0) {
            return $this->fail($output, $result['msg'], $result['code']);
        }

        if ($this->json) {
            return $this->emitOk($output, ['task_id' => $taskId, 'resolved' => $result['resolved'], 'round' => $result['round'], 'message' => $result['msg']]);
        }
        $output->line($result['msg']);
        foreach ($result['round'] as $item) {
            $output->line("  Q{$item['id']}: {$item['answer']}");
        }

        return ExitCode::OK;
    }
}
