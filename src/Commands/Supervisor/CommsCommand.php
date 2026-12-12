<?php

namespace Tether\Commands\Supervisor;

use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;

/**
 * sup:cycle / sup:status / sup:pending / sup:answer / sup:remind /
 * sup:rules-check / sup:report / sup:self-remind / sup:coder-self-remind.
 * Native port of the retired old/comms.php.
 *
 * The SUPERVISOR agent (a second Cursor window booted via boot.supervisor.md)
 * uses this to answer the coder's open questions after the human has had a
 * grace window to reply. The supervisor may
 * answer EVERY question — including deploy / production / destructive actions
 * and the coder's plan/understanding reviews — so the human does not need to
 * be in the loop. A fresh unread human message still always overrides.
 *
 * Every answer is author-typed: the supervisor's reply is appended to
 * user_communications with author=supervisor and the matching question is
 * stamped answered_by=supervisor, so the coder consumes it exactly like a
 * human reply while everyone can tell who answered.
 *
 * It also acts as a rules watchdog: it reminds the coder to re-read the
 * initial rules on a throttle (anti-forgetting) and flags rule-file changes.
 *
 * Exit codes: 0 ok, 1 usage/error, 2 nothing pending/no change/not due, 5
 * stood down (human is talking, grace not elapsed, already answered, or
 * throttled) — see SupervisorExitCode.
 */
final class CommsCommand extends Command
{
    private const DESCRIPTIONS = [
        'cycle' => 'One supervisor cycle: pending + rules-check + remind + report + self-remind. [--json]',
        'status' => 'Heartbeats, open questions, who is talking.',
        'pending' => 'Questions eligible to answer now (exit 2 = none). [--json]',
        'answer' => 'Answer a question: <qid> --select=<letter> [--text="..."] [--no-notify]',
        'remind' => 'Nudge the coder to re-read the rules (throttled). [--text="..."] [--force]',
        'rules-check' => 'Detect rule-file changes. [--peek]',
        'report' => 'Progress report (git status + reasoning) on the global cadence. [--force]',
        'self-remind' => 'Re-anchor the supervisor to its own rules (~30 min; exit 5 = not due).',
        'coder-self-remind' => 'Re-anchor the coder so it never silently stops polling (exit 5 = not due).',
    ];

    public function __construct(private readonly string $subcommand) {}

    public function name(): string
    {
        return 'sup:'.$this->subcommand;
    }

    public function description(): string
    {
        return self::DESCRIPTIONS[$this->subcommand];
    }

    public function usage(): string
    {
        return "php .tether/tether sup:{$this->subcommand} [flags]";
    }

    public function handle(Input $input, Output $output): int
    {
        // Mark the supervisor alive on every invocation so the coder can see it.
        tether_heartbeat('supervisor');

        return match ($this->subcommand) {
            'cycle' => $this->cmdCycle($input->hasFlag('json'), $output),
            'status' => $this->cmdStatus($output),
            'pending' => $this->cmdPending($input->hasFlag('json'), $output),
            'answer' => $this->cmdAnswer(
                $input->positional(0, '') ?? '',
                (string) $input->flag('text', ''),
                (string) $input->flag('select', ''),
                ! $input->hasFlag('no-notify'),
                $output,
            ),
            'remind' => $this->cmdRemind((string) $input->flag('text', ''), $input->hasFlag('force'), ! $input->hasFlag('no-notify'), $output),
            'rules-check' => $this->cmdRulesCheck($input->hasFlag('peek'), $output),
            'report' => $this->cmdReport($input->hasFlag('force'), ! $input->hasFlag('no-notify'), $output),
            'self-remind' => $this->cmdSelfRemind($input->hasFlag('force'), $output),
            'coder-self-remind' => $this->cmdCoderSelfRemind($input->hasFlag('force'), $output),
            default => $this->fail($output, "Unknown command: {$this->subcommand}"),
        };
    }

    private function fail(Output $output, string $message, int $code = ExitCode::ERROR): int
    {
        $output->error($message);

        return $code;
    }

    private function cmdStatus(Output $output): int
    {
        // Self-heal: stamp asked_at on any question the coder left unstamped so
        // it never becomes permanently unanswerable.
        tether_stamp_missing_asked_at();

        $data = tether_read();
        if ($data === null) {
            return $this->fail($output, 'Channel missing or unparseable.');
        }

        $agents = (isset($data['agents']) && is_array($data['agents'])) ? $data['agents'] : [];
        $output->line('Channel status: '.($data['status'] ?? 'unknown'));
        $output->line('Grace window: '.tether_grace_seconds().'s');
        $output->line('Human talking (unread human msg): '.(tether_has_unread_human($data) ? 'yes -> stand down' : 'no'));

        $output->line('Agents:');
        foreach (['coder', 'supervisor'] as $role) {
            $seen = $agents[$role]['last_seen'] ?? 'never';
            $output->line("  - {$role}: last_seen {$seen}");
        }

        $questions = tether_normalize_questions($data['questions_for_user'] ?? []);
        if ($questions === []) {
            $output->line('Open questions: none');

            return ExitCode::OK;
        }
        $output->line('Questions:');
        foreach ($questions as $q) {
            $state = $q['answered_by'] !== null ? "answered by {$q['answered_by']}" : 'OPEN';
            $output->line("  - [{$q['id']}] ({$state}) {$q['question']}");
            $opts = $this->formatQuestionOptions($q);
            if ($opts !== '') {
                $output->line($opts);
            }
        }

        return ExitCode::OK;
    }

    private function cmdPending(bool $json, Output $output): int
    {
        // Self-heal: stamp asked_at on any question the coder left unstamped so
        // the grace clock starts now and the question can become answerable.
        // Without this, a forgotten asked_at strands the question forever.
        tether_stamp_missing_asked_at();

        $data = tether_read();
        if ($data === null) {
            return $this->fail($output, 'Channel missing or unparseable.');
        }

        $eligible = tether_supervisor_answerable($data);

        if ($json) {
            $output->json($eligible);

            return $eligible === [] ? ExitCode::NOTHING : ExitCode::OK;
        }

        $summoned = tether_supervisor_summons($data) !== [];

        if ($eligible === []) {
            // human-only gating is disabled by directive — the supervisor
            // answers every kind of question now, so the only reasons to have
            // nothing to answer are: summoned-but-empty, an unread human
            // message, or grace.
            if ($summoned) {
                $why = 'summoned, but no open unanswered question to act on';
            } elseif (tether_has_unread_human($data)) {
                $why = 'a human message is unread (stand down)';
            } else {
                $why = 'no question past the grace window';
            }
            $output->line("(nothing to answer: {$why})");

            return ExitCode::NOTHING;
        }

        if ($summoned) {
            $output->line('(summoned by human -> grace bypassed; answer now)');
        }
        foreach ($eligible as $q) {
            $rec = $q['recommendation'] !== '' ? ' (Rec: '.$q['recommendation'].')' : '';
            $output->line($q['id']."\t".$q['question'].$rec);
            $opts = $this->formatQuestionOptions($q);
            if ($opts !== '') {
                $output->line($opts);
                $output->line('      -> answer: '.tether_cli()." sup:answer {$q['id']} --select=<letter> [--text=\"feedback\"]");
            }
        }

        return ExitCode::OK;
    }

    /**
     * Look up an open question (with its options) by id from the live channel.
     *
     * @return array<string,mixed>|null
     */
    private function findQuestion(string $questionId): ?array
    {
        $data = tether_read();
        if ($data === null) {
            return null;
        }
        foreach (tether_normalize_questions($data['questions_for_user'] ?? []) as $q) {
            if ((string) ($q['id'] ?? '') === $questionId) {
                return $q;
            }
        }

        return null;
    }

    /**
     * Render a question's options as "a) Label" lines ('' when none).
     *
     * @param  array<string,mixed>  $question
     */
    private function formatQuestionOptions(array $question): string
    {
        $options = tether_question_options($question);
        if ($options === []) {
            return '';
        }
        $lines = [];
        foreach ($options as $opt) {
            $lines[] = '      '.$opt['key'].') '.$opt['label'];
        }

        return implode("\n", $lines);
    }

    /**
     * The supervisor answers a question. It may SELECT an option letter (the
     * same way the human taps a poll / replies "Q1: a"), give freeform --text
     * feedback, or both (the feedback is remembered alongside the selection).
     * --select is expanded against the question's options into the canonical
     * "key (Label)" form so the recorded answer is self-describing and folds
     * cleanly into the task's recommendations (task:resolve).
     */
    private function cmdAnswer(string $questionId, string $text, string $select, bool $notify, Output $output): int
    {
        $text = trim($text);
        $select = trim($select);
        if ($questionId === '' || ($text === '' && $select === '')) {
            return $this->fail($output, "Usage: tether sup:answer <qid> --select=<letter> [--text=\"feedback\"]\n   or: tether sup:answer <qid> --text=\"freeform answer\"\n(run `tether sup:pending` to see each question's options)");
        }

        // Expand a selected letter into "key (Label)" using the question's options.
        if ($select !== '') {
            $question = $this->findQuestion($questionId);
            if ($question === null) {
                return $this->fail($output, "No open question with id {$questionId} (run `tether sup:pending`).");
            }
            $options = tether_question_options($question);
            $matched = null;
            foreach ($options as $opt) {
                if (strcasecmp((string) $opt['key'], $select) === 0) {
                    $matched = $opt;
                    break;
                }
            }
            if ($matched === null) {
                $valid = implode(', ', array_map(static fn (array $o): string => (string) $o['key'], $options));

                return $this->fail($output, "Option '{$select}' is not valid for Q{$questionId}. Valid: ".($valid !== '' ? $valid : '(none)').'.');
            }
            $selectionText = $matched['key'].' ('.$matched['label'].')';
            $text = $text === '' ? $selectionText : $selectionText.' — '.$text;
        }

        $result = tether_supervisor_answer($questionId, $text);
        if (! $result['ok']) {
            return $this->fail($output, 'Stood down: '.$result['reason'], SupervisorExitCode::STOOD_DOWN);
        }

        $output->line("Answered question {$questionId} (author=supervisor, msg {$result['message_id']}).");

        // If a human summon triggered this answer, consume the summon once
        // every open question is answered, so it doesn't linger (which would
        // keep the supervisor re-evaluating and double-prompt the coder).
        $after = tether_read();
        if ($after !== null) {
            $openRemains = false;
            foreach (tether_normalize_questions($after['questions_for_user'] ?? []) as $q) {
                if ($q['answered_by'] === null) {
                    $openRemains = true;
                    break;
                }
            }
            if (! $openRemains) {
                $summonIds = array_map(static fn (array $m): string => $m['id'], tether_supervisor_summons($after));
                if ($summonIds !== []) {
                    tether_mark_read($summonIds);
                    $output->line('Consumed human summon(s): '.implode(', ', $summonIds).'.');
                }
            }
        }

        if (! $notify) {
            return ExitCode::OK;
        }

        return $this->supervisorNotify("Supervisor answer (Q{$questionId}):\n".trim($text), 'Answer recorded', $output);
    }

    /**
     * Default "re-read the rules" reminder text. Leads with the exact kickoff
     * anchor so the coder re-surfaces boot.coder.md and the rule files it
     * points to. This counters drift/hallucination after Cursor summarizes the
     * conversation and the coder loses the main rules.
     */
    private function defaultRemindText(): string
    {
        return tether_critical_rules_banner()."\n\n"
            .'Read '.tether_path('docs/boot.coder.md').' and do exactly what it says. '
            .'Cursor may have summarized the conversation - re-read boot.coder.md and the rules it '
            .'points to (the project rules file, CODING_RULES.md) so you do not lose the main rules, then '
            .'confirm your current work still matches them.';
    }

    /**
     * Queue a throttled reminder to the coder. Resolves the default text when
     * empty and performs the locked channel write, but does NOT post to
     * Telegram (the caller decides whether to notify, preserving stdout
     * ordering). Shared by the standalone `remind` and the consolidated `cycle`.
     *
     * @return array{sent:bool, reason:string, message_id:?string, text:string}
     */
    private function runRemind(string $text, bool $force): array
    {
        if ($text === '') {
            $text = $this->defaultRemindText();
        }

        $result = tether_supervisor_remind($text, $force);

        return [
            'sent' => $result['ok'],
            'reason' => $result['reason'],
            'message_id' => $result['message_id'],
            'text' => $text,
        ];
    }

    private function cmdRemind(string $text, bool $force, bool $notify, Output $output): int
    {
        $result = $this->runRemind($text, $force);

        if (! $result['sent']) {
            // Throttled / stood down is a normal no-op, not an error.
            $output->line('No reminder sent: '.$result['reason']);

            return SupervisorExitCode::STOOD_DOWN;
        }

        $output->line("Reminder queued for the coder (author=supervisor, msg {$result['message_id']}).");

        if ($notify) {
            return $this->supervisorNotify("Supervisor reminder to coder:\n".$result['text'], 'Reminder queued', $output);
        }

        return ExitCode::OK;
    }

    /**
     * Compute the rule-file change set (and rebaseline unless $peek). Shared by
     * the standalone `rules-check` and the consolidated `cycle`.
     *
     * @return array{first_run:bool, changed:bool, changed_files:list<string>}
     */
    private function runRulesCheck(bool $peek = false): array
    {
        $changes = tether_rules_changes($peek);

        if ($changes['first_run']) {
            return ['first_run' => true, 'changed' => false, 'changed_files' => []];
        }

        $hits = [];
        foreach ($changes['changed'] as $f) {
            $hits[] = "changed: {$f}";
        }
        foreach ($changes['added'] as $f) {
            $hits[] = "added: {$f}";
        }
        foreach ($changes['removed'] as $f) {
            $hits[] = "removed: {$f}";
        }

        return ['first_run' => false, 'changed' => $hits !== [], 'changed_files' => $hits];
    }

    private function cmdRulesCheck(bool $peek, Output $output): int
    {
        $result = $this->runRulesCheck($peek);

        if ($result['first_run']) {
            $output->line('Rules baseline established (first run); no prior fingerprint to compare.');

            return ExitCode::OK;
        }

        if (! $result['changed']) {
            $output->line('No rule-file changes since last check.');

            return ExitCode::NOTHING;
        }

        $output->line('Rule files changed:');
        foreach ($result['changed_files'] as $hit) {
            $output->line("  - {$hit}");
        }
        $output->line('Review the diff and confirm the coder is still following them.');

        return ExitCode::OK;
    }

    /**
     * Build (and record) a coder progress report for a given channel snapshot.
     * Owns the cadence/working gate, the git+reasoning summary, and the
     * unchanged-fingerprint detection, but does NOT post to Telegram (the
     * caller decides, preserving stdout ordering). Returns sent=false
     * (reason=not_due) when there is nothing to report.
     *
     * @param  array<string,mixed>  $data
     * @return array{sent:bool, reason:string, unchanged?:bool, changed_files?:int, running?:string, status?:string, task?:string, message?:string}
     */
    private function runReport(array $data, bool $force): array
    {
        // tether_supervisor_report_due owns the "is the coder working + is it
        // time" decision (global cadence, not per-task). --force bypasses the
        // cadence/working gate for an on-demand report. Either way we get a
        // task descriptor (the real active task, or a synthetic one in a gap).
        $active = $force
            ? (tether_active_task(tether_normalize_tasks($data['tasks'] ?? [])) ?? [
                'id' => '',
                'description' => '(no active task - forced report)',
                'status' => is_string($data['status'] ?? null) ? $data['status'] : 'working',
                'started_at' => null,
            ])
            : tether_supervisor_report_due($data);

        if ($active === null) {
            return ['sent' => false, 'reason' => 'not_due'];
        }

        $started = ($active['started_at'] ?? null) !== null ? strtotime((string) $active['started_at']) : false;
        $elapsed = $started !== false ? max(0, time() - $started) : 0;
        $mins = intdiv($elapsed, 60);
        $secs = $elapsed % 60;

        // What has the coder actually changed on disk?
        $root = tether_root();
        $gitLines = [];
        exec('git -C '.escapeshellarg($root).' status --short '.tether_null_redirect(), $gitLines);
        $changed = count($gitLines);
        $gitPreview = implode("\n", array_map(static fn (string $l): string => '  '.$l, array_slice($gitLines, 0, 8)));
        if ($changed > 8) {
            $gitPreview .= "\n  ... +".($changed - 8).' more';
        }

        // The coder's current thinking.
        $reasons = is_array($data['agent_reasoning'] ?? null) ? $data['agent_reasoning'] : [];
        $reasonLines = [];
        foreach (array_slice($reasons, 0, 3) as $r) {
            if (is_string($r) && trim($r) !== '') {
                $reasonLines[] = '- '.trim($r);
            }
        }

        // Fingerprint the *meaningful* state (active task, on-disk changes,
        // current reasoning) but NOT the elapsed clock, which always ticks. If
        // it matches the previously reported fingerprint nothing has actually
        // moved, so post a terse "same" notice instead of the full report.
        $fingerprint = sha1(implode('|', [
            (string) ($active['id'] ?? ''),
            (string) ($active['status'] ?? ''),
            implode("\n", $gitLines),
            implode("\n", $reasonLines),
        ]));
        $agents = (isset($data['agents']) && is_array($data['agents'])) ? $data['agents'] : [];
        $lastFingerprint = $agents['supervisor']['last_report_fingerprint'] ?? null;
        $unchanged = is_string($lastFingerprint) && $lastFingerprint === $fingerprint;

        if ($unchanged) {
            $msg = "Coder progress report: same\n";
            $msg .= 'Task: '.$active['description']."\n";
            $msg .= "Running: {$mins}m {$secs}s (status: {$active['status']}) - no change since last report\n";
        } else {
            $msg = "Coder progress report\n";
            $msg .= 'Task: '.$active['description']."\n";
            $msg .= "Running: {$mins}m {$secs}s (status: {$active['status']})\n";
            $msg .= "Git: {$changed} changed file(s)".($gitPreview !== '' ? ":\n".$gitPreview : '')."\n";
            if ($reasonLines !== []) {
                $msg .= "Reasoning:\n".implode("\n", $reasonLines)."\n";
            }
        }

        tether_mark_reported($fingerprint);

        return [
            'sent' => true,
            'reason' => $unchanged ? 'unchanged' : 'reported',
            'unchanged' => $unchanged,
            'changed_files' => $changed,
            'running' => "{$mins}m {$secs}s",
            'status' => (string) ($active['status'] ?? ''),
            'task' => (string) ($active['description'] ?? ''),
            'message' => rtrim($msg),
        ];
    }

    private function cmdReport(bool $force, bool $notify, Output $output): int
    {
        $data = tether_read();
        if ($data === null) {
            return $this->fail($output, 'Channel missing or unparseable.');
        }

        $result = $this->runReport($data, $force);

        if (! $result['sent']) {
            $output->line('Not due: coder idle/done or already reported this window.');

            return ExitCode::NOTHING;
        }

        $output->line(($result['unchanged'] ? 'Report unchanged' : 'Report built')." (task running {$result['running']}, {$result['changed_files']} changed files).");

        if ($notify) {
            return $this->supervisorNotify($result['message'], $result['unchanged'] ? 'Report unchanged' : 'Report recorded', $output);
        }

        return ExitCode::OK;
    }

    /**
     * The supervisor self-anchor text (printed into the supervisor's OWN
     * window so it re-reads its duties). Deliberately STDOUT-only at the
     * call sites.
     */
    private function selfRemindAnchorText(): string
    {
        return "SUPERVISOR SELF-ANCHOR (every ~30m) — re-read your OWN rules now so context\n".
            "summarization cannot make you drift from your duties:\n".
            '  - '.tether_path('docs/boot.supervisor.md')."      (your role + answer loop)\n".
            '  - '.tether_path('docs/supervisor-polling.md')."   (your cycle mechanics)\n".
            "Your four duties: (1) answer the coder's grace-elapsed questions — ALL of\n".
            "them now, including deploy/prod/destructive and plan reviews, (2) act as a\n".
            "coding-rules sanity check, (3) remind the coder to re-read its rules, (4) post a\n".
            "progress report every ~5 min while the coder works. You NEVER code, run tether task:*,\n".
            "or commit yourself. The human always overrides — stand down on any unread human\n".
            "message. Keep polling every 30s; never stop on your own.\n";
    }

    /**
     * Decide whether the supervisor self-anchor is due and (when it is) record
     * the throttle stamp. Returns the anchor text to print.
     *
     * @param  array<string,mixed>  $data
     * @return array{triggered:bool, reason:string, anchor:?string}
     */
    private function runSelfRemind(array $data, bool $force): array
    {
        if (! $force && ! tether_supervisor_self_remind_due($data)) {
            return ['triggered' => false, 'reason' => 'not_due', 'anchor' => null];
        }

        tether_mark_self_reminded();

        return ['triggered' => true, 'reason' => $force ? 'forced' : 'due', 'anchor' => $this->selfRemindAnchorText()];
    }

    private function cmdSelfRemind(bool $force, Output $output): int
    {
        $data = tether_read();
        if ($data === null) {
            return $this->fail($output, 'Channel missing or unparseable.');
        }

        $result = $this->runSelfRemind($data, $force);

        if (! $result['triggered']) {
            $output->line('Not due: supervisor re-anchored within the throttle window.');

            return SupervisorExitCode::STOOD_DOWN;
        }

        // STDOUT-only self-anchor: this prints into the supervisor's OWN
        // window so it re-reads its duties. It deliberately does NOT inject a
        // channel message or post to Telegram (that would be noise the
        // coder/human do not need).
        fwrite(STDOUT, (string) $result['anchor']);

        return ExitCode::OK;
    }

    /**
     * Decide whether the CODER self-anchor is due and (when it is) record the
     * throttle stamp. Mirrors runSelfRemind for the coder so the coder loop
     * can re-anchor itself on the same cadence.
     *
     * @param  array<string,mixed>  $data
     * @return array{triggered:bool, reason:string, anchor:?string}
     */
    private function runCoderSelfRemind(array $data, bool $force): array
    {
        if (! $force && ! tether_coder_self_remind_due($data)) {
            return ['triggered' => false, 'reason' => 'not_due', 'anchor' => null];
        }

        tether_mark_coder_self_reminded();

        return ['triggered' => true, 'reason' => $force ? 'forced' : 'due', 'anchor' => tether_coder_self_remind_anchor_text()];
    }

    private function cmdCoderSelfRemind(bool $force, Output $output): int
    {
        $data = tether_read();
        if ($data === null) {
            return $this->fail($output, 'Channel missing or unparseable.');
        }

        $result = $this->runCoderSelfRemind($data, $force);

        if (! $result['triggered']) {
            $output->line('Not due: coder re-anchored within the throttle window.');

            return SupervisorExitCode::STOOD_DOWN;
        }

        // STDOUT-only self-anchor printed into the coder's OWN window so it
        // re-reads boot.coder.md and confirms it must keep polling. No channel
        // write, no Telegram.
        fwrite(STDOUT, (string) $result['anchor']);

        return ExitCode::OK;
    }

    /**
     * Compute the supervisor's "pending" decision for a channel snapshot:
     * which open questions are answerable now, whether the human summoned,
     * and whether/why the supervisor must stand down. Pure read, no side
     * effects. Shared by `cycle`.
     *
     * @param  array<string,mixed>  $data
     * @return array{has_pending:bool, count:int, summoned:bool, stand_down:bool, stand_down_reason:?string, questions:list<array<string,mixed>>}
     */
    private function runPending(array $data): array
    {
        $eligible = tether_supervisor_answerable($data);
        $summoned = tether_supervisor_summons($data) !== [];
        $standDown = ! $summoned && tether_has_unread_human($data);

        if ($eligible !== []) {
            $reason = null;
        } elseif ($standDown) {
            $reason = 'unread_human_message';
        } elseif ($summoned) {
            $reason = 'summoned_but_no_open_question';
        } else {
            $reason = 'no_question_past_grace';
        }

        return [
            'has_pending' => $eligible !== [],
            'count' => count($eligible),
            'summoned' => $summoned,
            'stand_down' => $standDown,
            'stand_down_reason' => $reason,
            'questions' => array_map(static fn (array $q): array => [
                'id' => $q['id'],
                'question' => $q['question'],
                'recommendation' => $q['recommendation'],
                // Lettered options so the supervisor can --select like the
                // human taps.
                'options' => tether_question_options($q),
            ], $eligible),
        ];
    }

    /**
     * Consolidated supervisor cycle: run pending + rules-check + remind +
     * report + self-remind in a single invocation and emit ONE composite
     * result, so the supervisor loop needs only `tether sup:cycle --json` per
     * iteration.
     *
     * The remind/report/self-remind side effects (channel writes + Telegram
     * posts) happen INSIDE this call exactly as the standalone commands
     * would, so the supervisor only has to act on `pending` (answer one
     * question) and re-read any changed rules; everything else is already
     * done. While an unread human message is open (and it is not a summon)
     * the watchdogs stand down entirely — the human always wins.
     */
    private function cmdCycle(bool $json, Output $output): int
    {
        // Self-heal: stamp asked_at on any unstamped open question so the
        // grace clock starts and the question can become answerable.
        tether_stamp_missing_asked_at();

        $data = tether_read();
        if ($data === null) {
            if ($json) {
                $output->json(['ok' => false, 'error' => 'channel missing or unparseable']);

                return ExitCode::ERROR;
            }

            return $this->fail($output, 'Channel missing or unparseable.');
        }

        $out = ['ok' => true];

        // 1) Pending — what the supervisor may answer now (it still answers
        //    via `tether sup:answer`; cycle only surfaces the decision).
        $pending = $this->runPending($data);
        $out['pending'] = [
            'has_pending' => $pending['has_pending'],
            'count' => $pending['count'],
            'summoned' => $pending['summoned'],
            'questions' => $pending['questions'],
            'stand_down_reason' => $pending['stand_down_reason'],
        ];

        // 2) Stand down: an unread human message (not a summon) means the
        //    human is talking — skip every watchdog so the human always wins.
        if ($pending['stand_down']) {
            $out['rules'] = ['checked' => false, 'changed' => false, 'changed_files' => [], 'reason' => 'stand_down'];
            $out['reminder'] = ['sent' => false, 'reason' => 'stand_down'];
            $out['report'] = ['sent' => false, 'reason' => 'stand_down'];
            $out['self_remind'] = ['triggered' => false, 'reason' => 'stand_down'];

            return $this->emitCycle($out, $json, $output);
        }

        // 3) Rules watchdog (rebaseline, like the standalone command).
        $rules = $this->runRulesCheck(false);
        $out['rules'] = [
            'checked' => true,
            'changed' => $rules['changed'],
            'changed_files' => $rules['changed_files'],
            'reason' => $rules['first_run'] ? 'first_run' : ($rules['changed'] ? 'changed' : 'no_change'),
        ];

        // 4) Reminder to the coder (throttled; post to Telegram on a real send).
        $remind = $this->runRemind('', false);
        if ($remind['sent']) {
            $this->supervisorNotify("Supervisor reminder to coder:\n".$remind['text'], 'Reminder queued', $output);
        }
        $out['reminder'] = [
            'sent' => $remind['sent'],
            'reason' => $remind['reason'],
            'message_id' => $remind['message_id'],
        ];

        // 5) Progress report (global cadence; post to Telegram on a real send).
        $report = $this->runReport($data, false);
        if ($report['sent']) {
            $this->supervisorNotify($report['message'], ($report['unchanged'] ?? false) ? 'Report unchanged' : 'Report recorded', $output);
            $out['report'] = [
                'sent' => true,
                'reason' => $report['reason'],
                'unchanged' => $report['unchanged'],
                'changed_files' => $report['changed_files'],
                'running' => $report['running'],
            ];
        } else {
            $out['report'] = ['sent' => false, 'reason' => $report['reason']];
        }

        // 6) Self-anchor (throttled; STDOUT-only, never posts to Telegram).
        //    The anchor text rides in the JSON so the supervisor re-reads its
        //    rules.
        $self = $this->runSelfRemind($data, false);
        $out['self_remind'] = ['triggered' => $self['triggered'], 'reason' => $self['reason']];
        if ($self['triggered'] && $self['anchor'] !== null) {
            $out['self_remind']['anchor'] = $self['anchor'];
        }

        return $this->emitCycle($out, $json, $output);
    }

    /**
     * Emit the composite cycle result. JSON mode prints one object; the
     * human-readable mode prints a terse one-line-per-stage summary.
     *
     * @param  array<string,mixed>  $out
     */
    private function emitCycle(array $out, bool $json, Output $output): int
    {
        if ($json) {
            $output->json($out);

            return ExitCode::OK;
        }

        $pending = $out['pending'] ?? [];
        $rules = $out['rules'] ?? [];
        $reminder = $out['reminder'] ?? [];
        $report = $out['report'] ?? [];
        $self = $out['self_remind'] ?? [];

        $output->line('Cycle summary:');
        $output->line('  pending: '.(! empty($pending['has_pending']) ? ((int) ($pending['count'] ?? 0)).' answerable' : 'none')
            .(! empty($pending['stand_down_reason']) ? " ({$pending['stand_down_reason']})" : ''));
        $output->line('  rules:   '.(! empty($rules['changed']) ? 'changed: '.implode(', ', $rules['changed_files'] ?? []) : ($rules['reason'] ?? 'no_change')));
        $output->line('  remind:  '.(! empty($reminder['sent']) ? 'sent' : 'no ('.($reminder['reason'] ?? '').')'));
        $output->line('  report:  '.(! empty($report['sent']) ? 'sent' : 'no ('.($report['reason'] ?? '').')'));
        $output->line('  self:    '.(! empty($self['triggered']) ? 'anchored' : 'not due'));

        return ExitCode::OK;
    }

    /**
     * Post a message via the supervisor bot. Treats a notify failure as a
     * soft warning on the standalone paths (the channel write already
     * succeeded); returns the exit code so callers can propagate it.
     */
    private function supervisorNotify(string $message, string $recordedLabel, Output $output): int
    {
        $tether = dirname(__DIR__, 3).'/tether';
        $cmd = 'php '.escapeshellarg($tether).' notify:send --role=supervisor --message='.escapeshellarg($message).' 2>&1';
        exec($cmd, $execOutput, $code);
        if ($code !== 0) {
            $detail = trim(implode("\n", $execOutput));
            $detail = $detail !== '' ? ' '.$detail : '';
            $output->error("{$recordedLabel}, but Telegram notify failed (exit {$code}).{$detail}");

            return ExitCode::ERROR;
        }
        $output->line('Posted to Telegram via supervisor bot.');

        return ExitCode::OK;
    }
}
