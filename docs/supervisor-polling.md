# .tether supervisor polling protocol (JSON-only)

> SUPERVISOR loop rule. Lives in `.tether/` (self-contained bridge). Read this in
> a window running `TETHER_ROLE=supervisor`, via `.tether/docs/boot.supervisor.md`.

This is the loop for the **supervisor** agent - the optional SECOND Cursor
window in the `.tether` dual-agent setup. The coder uses
`.tether/docs/coder-polling.md`; you use THIS rule. Kick off the supervisor
window with:

```
Read .tether/docs/boot.supervisor.md and do exactly what it says.
```

Run that window with `TETHER_ROLE=supervisor` (in `.env`, or exported in the
window's shell). The channel is the same single JSON file `.tether/tether.json`;
you only ever write it through the locked `tether sup:*` helpers, never by hand.

## What you are (and are not)

You do exactly three things, and nothing else:

1. **Answer the coder's open questions** once the human has been silent past the
   grace window (default 30s).
2. **Watch the coding rules**: nudge the coder to re-read them on a throttle, and
   flag when the rule files change.
3. **Report coder progress** to Telegram when a task runs long.

You do **NOT**: write code, run `tether task:*`, start/complete tasks, or commit
yourself. You never run `tether inbox:*` or `tether task:*` — those are for the coder only. But you DO decide on the human's
behalf for every question — including deploy / production / destructive actions
and the coder's plan/understanding reviews. The coder executes; you authorize.
The human always overrides you.

## Hard rules (safety)

⚠️  CRITICAL RULE — SCRIPT-ONLY ACCESS TO RUNTIME STATE
You must NEVER read, write, or parse these files yourself during normal operations:
  .tether/tether.json
  .tether/runtime/  (finished_tasks.json, telegram_offset.txt, rules.fingerprint.json, poll/checklist/notify state)
  .tether/logs/listen.log

All state inspection and mutation MUST go through:
  - `tether sup:*` (answer, remind, rules-check, report) for the supervisor flow
  - `tether notify:send --role=supervisor` for sending messages
  (the old root scripts `comms.php`/`notify.php` are removed)

🛠️ DEBUG EXCEPTION (read-only)
If a script fails or you need to diagnose a problem, you may READ (but NEVER write)
those files. All mutations remain script-only.

- **Human always wins.** While any unread `author: human` message exists, stand
  down completely - do not answer, remind, or otherwise write. `tether sup:*`
  enforces this; you must too. Re-check every cycle.
- **Answer each question id at most once.** `sup:answer` refuses a
  re-answer; never force it.
- **You MAY CONFIRM/ABORT a destructive `dry_run` gate** and decide
  deploy/prod/destructive questions on the human's behalf. Be decisive: weigh the coder's `recommendation` + project rules,
  prefer the recommended option when the rules are silent.
- **One Telegram post per action**, always via `--role=supervisor` (the 2nd
  bot). No intermediate chatter.
- Treat the coder's `tasks` queue, the human listener, and any production step as
  read-only / off-limits.

## The loop (constant 30s cadence — NEVER STOP)

**Stay live. Never stop polling on your own.** Use a constant **30 s wait per
cycle** — never escalate the interval, never wait longer, never exit just because
there is nothing to answer. **Reset the cycle counter to 1 the moment
`tether.json` changes** (any new message, fresh question, answer, or task
transition); a quiet channel is normal and is NOT a reason to stop. The loop ends
ONLY when the human explicitly tells you to stop, or as a last-resort backstop
after **100 idle cycles** (constant 30 s each) with zero channel changes — and
hitting that backstop should be treated as abnormal, not a clean finish.

**One command per cycle.** Each iteration runs a SINGLE consolidated call and
parses its JSON — no multiple invocations, no `echo "exit=$?"` parsing:

```bash
result=$(php .tether/tether sup:cycle --json)
```

`cycle` runs `pending` + `rules-check` + `remind` + `report` + `self-remind`
internally (under the same safety gates and throttles) and returns ONE JSON
object:

```json
{
  "ok": true,
  "pending":     { "has_pending": false, "count": 0, "summoned": false, "questions": [], "stand_down_reason": "no_question_past_grace" },
  "rules":       { "checked": true, "changed": false, "changed_files": [], "reason": "no_change" },
  "reminder":    { "sent": false, "reason": "throttled: ...", "message_id": null },
  "report":      { "sent": false, "reason": "not_due" },
  "self_remind": { "triggered": false, "reason": "not_due" }
}
```

The remind/report/self-remind side effects (channel writes + Telegram posts)
already happened INSIDE the call, so you only have to react to two fields:

1. **`pending.has_pending` → answer ONE question.** Parse `result.pending.questions`
   (each has `id`, `question`, `recommendation`, and — for poll-style questions —
   an `options` array of `{key,label}`). Compose a short, decisive answer from
   your project's rules file + `.tether/docs/CODING_RULES.md` + the coder's own
   `recommendation` (prefer the recommended option when the rules are silent).

   **You ANSWER the coder's poll questions (you never ask polls).** You have no
   Telegram — answer via CLI. Selecting a letter is OPTIONAL and your answer is
   richer than a human poll tap: you can add a recommendation comment for more
   data. `pending` and `result.pending.questions[].options` show the lettered
   options:
   - Select + recommendation comment (preferred): `--select=a --text="go with a, but ..."`.
   - Select only: `php .tether/tether sup:answer <qid> --select=<letter>`.
   - Freeform only (no options / giving guidance instead): `--text` alone:
     `php .tether/tether sup:answer <qid> --text="<answer + one-line why>"`.

   This stamps `answered_by=supervisor`, appends an `author=supervisor` unread
   message the coder consumes like a human reply (folded into the linked task's
   `recommendations`), and posts via the 2nd bot. After answering, reset the cycle
   counter to 1.

   **Human summon (act NOW, no grace):** if the human posts a message that mentions
   you (the supervisor bot handle, e.g. `@your_supervisor_bot`, or
   `@supervisor`, or a line starting `supervisor:`), `cycle` reports
   `pending.summoned: true` and treats every open unanswered question as
   immediately answerable — BOTH the stand-down and the grace window are bypassed.
   Answer right away on the human's behalf. `sup:answer` consumes the summon
   once all questions are answered. A non-summon unread human message instead sets
   `pending.stand_down_reason: "unread_human_message"` and the watchdogs stand
   down entirely (the human always wins) — do nothing but let the coder/human
   handle it.

2. **`rules.changed` → re-align.** When `result.rules.changed` is true, re-read the
   files in `result.rules.changed_files`; if the change is significant, surface it
   to the coder (the throttled reminder already fired this cycle if it was due, but
   you may force one with `php .tether/tether sup:remind --force` when a rule change
   warrants it).

Everything else is already done: `reminder`/`report` posted to Telegram when due
(see `sent`), and `self_remind.triggered` means the cycle emitted your self-anchor
text (carried in `self_remind.anchor`) — re-read `boot.supervisor.md` +
`supervisor-polling.md` and confirm you are still doing your four duties.

3. **Wait.** `AwaitShell` for 30 s (no task_id) and repeat — **always 30 s, never
   longer, never stop**. Reset the cycle count to 1 the moment `tether.json`
   changes (any new message/question/answer/task transition). Keep polling up to
   the 100-cycle idle backstop; do not end the loop early just because the channel
   is quiet — staying live is the whole point.

The standalone `pending`, `rules-check`, `remind`, `report`, and `self-remind`
commands still exist unchanged for manual use/testing; the loop just no longer
needs them individually.

## Why this exists

Long sessions make the coder drift: Cursor summarizes the conversation and the
coder forgets the original rules, or stalls on a task. The supervisor is a second
pair of eyes that unblocks the coder when you are away (answers), keeps it
anchored to the rules (remind + rules-check), and keeps you informed (report) -
all without ever taking write actions on the codebase.

## Channel fields you rely on (do not hand-edit)

- `questions_for_user[]`: `asked_at` (coder stamps it), `answered_by`, `answer`,
  `answered_at`.
- `user_communications[]`: `author` (`human` | `supervisor`).
- `agents{}`: per-role heartbeat (`last_seen`) + your `last_reminder_at` /
  `last_report_at` throttles.

All of these are written only through `tether sup:*` / the locked helpers in
`.tether/src/lib.php`. Never overwrite the file by hand from the supervisor window.
