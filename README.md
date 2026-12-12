# any-loop — Telegram bridge for coding agents (local only)

**Bot:** your coding-agent bot — `@<your_agent_bot>` (id `<bot_id>`). Open it in
Telegram to chat with the loop (token/chat id live in the project `.env`).

**Optional supervisor bot** (dual-agent mode, see below): a second bot posts to
the SAME chat as a visually distinct sender, used by a supervisor window to
answer the coder's questions when you're away.

Everything here is **gitignored** (`tether/.gitignore` is `*`). Nothing in this
folder is ever committed, so the bridge never pollutes the project repo. These
are standalone PHP scripts (cURL + mbstring).

## Install (first time, any OS)

Tether lives in a `tether/` folder inside the project you want the agent to work on.
Every step below is a plain command that works the same in macOS/Linux Terminal and in
Windows PowerShell or cmd: no bash, Git Bash, WSL or symlinks needed. (No PHP? Use the
Docker route below instead.)

**1. Install the requirements** (once per machine): git, and PHP 8.1+ with the `curl` and
`mbstring` extensions.

| OS | How |
|---|---|
| macOS | `brew install php` |
| Ubuntu / Debian | `sudo apt install php-cli php-curl php-mbstring` |
| Windows | Download PHP from https://windows.php.net/download, add the folder to `PATH`, and in `php.ini` enable `extension=curl` and `extension=mbstring` |

Check with `php -v` and `php -m` (the list must include `curl` and `mbstring`).

**2. Make a Telegram bot** (once): in Telegram, message `@BotFather`, send `/newbot`, and
copy the token it gives you. Then send any message (e.g. `hi`) to your new bot, open
`https://api.telegram.org/bot<TOKEN>/getUpdates` in a browser, and copy `"chat":{"id":...}`.
That number is your chat id.

**3. Add tether to your project.** In a terminal, from your project's root folder:

```
git clone https://github.com/mrmacsi/any-loop tether
```

Keep it out of your project's git: add a line `tether/` to the project's `.gitignore`
(macOS/Linux: `echo "tether/" >> .gitignore`; PowerShell: `Add-Content .gitignore "tether/"`).

Any folder name works (`git clone ... agent-bridge`); just use that name wherever this
README says `tether/`. Older installs in a hidden `.tether/` folder keep working as they are.

**4. Add your Telegram settings.** Copy the example file to the project root as `.env`
(macOS/Linux: `cp tether/.env.example .env`; PowerShell/cmd: `copy tether\.env.example .env`),
then fill in:

```
TELEGRAM_BOT_TOKEN=<token from step 2>
TELEGRAM_CHAT_ID=<chat id from step 2>
```

Never commit `.env` or paste the token into chat.

**5. Check it.** Both must end with READY / HEALTHY:

```
php tether/tether system:preflight
php tether/tether system:start
php tether/tether system:doctor
```

`system:start` starts the Telegram listener in the background (safe to run again; it never
starts a second one). `php tether/tether system:stop` stops it.

**6. Start the agent.** Open Claude Code, Codex or Cursor in the project root and paste:

```
Read tether/docs/boot.coder.md and do exactly what it says.
```

From then on you talk to the agent from Telegram. To update tether later, run
`git -C tether pull`.

### Working on any-loop itself

There is one layout: tether lives in a `tether/` folder inside a project. To develop
any-loop, clone it that way into any folder (a scratch one is fine) and work inside it:

```
mkdir tether-dev && cd tether-dev
git clone https://github.com/mrmacsi/any-loop tether
```

Run the agent from `tether-dev` and edit/commit inside `tether-dev/tether`.

Docker works the same way from `tether-dev`: always pass `-f tether/docker-compose.yml`
(as in the Docker section below).

## Docker (any OS, no PHP needed)

No local PHP needed. Requires Docker Desktop (on Windows: WSL 2 backend) and git.

1. From your project root, clone it and add `tether/` to your project's `.gitignore`:

   ```
   git clone https://github.com/mrmacsi/any-loop tether
   ```

2. Create `.env` in the project root with at least `TELEGRAM_BOT_TOKEN` and
   `TELEGRAM_CHAT_ID` (see "Setup" below).
3. Build and check:

   ```
   docker compose -f tether/docker-compose.yml build
   docker compose -f tether/docker-compose.yml run --rm tether system:doctor
   ```

4. Start the Telegram listener (keeps running, restarts with Docker):

   ```
   docker compose -f tether/docker-compose.yml up -d listener
   ```

5. Optional admin page at http://127.0.0.1:8787/:

   ```
   docker compose -f tether/docker-compose.yml up -d admin
   ```

6. Kick off your agent (Codex, Claude Code, Cursor) with:

   ```
   Read tether/docs/boot.coder.md and do exactly what it says. PHP is not installed:
   run every `php tether/tether <cmd>` as `docker compose -f tether/docker-compose.yml run --rm tether <cmd>`,
   and skip `system:start` (the listener already runs in Docker).
   ```

Stop everything with `docker compose -f tether/docker-compose.yml down`.

Shortcut for typing commands yourself in PowerShell:

```
function tether { docker compose -f tether/docker-compose.yml run --rm tether @args }
tether task:list
```

The project root is mounted at `/workspace`, so this repo is `/workspace/tether`
inside the container. Clone with git's default settings: `.gitattributes` keeps
LF line endings so the scripts run in the container.

## Hosts

any-loop works with any agent that can run shell commands (`php tether/tether ...`):
Codex CLI, Claude Code or Cursor. Start the agent in the project root and paste the
same kickoff line (below); nothing else differs per host.

## Kickoff (how to start the loop)

Paste the matching one-liner into your agent (Codex CLI, Claude Code or Cursor) at the start of a session:

- **Coder window** (the main loop):

```
Read tether/docs/boot.coder.md and do exactly what it says.
```

- **Supervisor window** (optional 2nd window — set `TETHER_ROLE=supervisor`):

```
Read tether/docs/boot.supervisor.md and do exactly what it says.
```

That keeps the chat message minimal; the real instructions live in
`tether/docs/boot.coder.md` (read rule files → `php tether/tether system:start` → read
channel → work tasks via `tether task:*` → poll forever). The old root pointer
files (`tether/boot.md`, `tether/boot.coder.md`, ...) have been removed —
kickoffs must use the `docs/` paths.

The two windows are **independent agent sessions** — pasting the supervisor
kickoff in a second window does NOT touch or "crash" the coder's window. They
only share `tether/tether.json` + the one Telegram listener, and every shared
write is `flock`-serialized, so they never corrupt each other. See "Dual-agent
mode" below for the full behavior.

Notes:

- `system:start` is idempotent; re-running it never spawns a second listener. It uses
the container named by `TETHER_APP_CONTAINER` when set, otherwise the host.
- `REMAINING_TASKS.md` at the repo root is just a pointer to this channel.

## Admin page (edit prompts / channel JSON)

```
php tether/tether admin:serve [--host=127.0.0.1] [--port=8787] [--notify]   # http://127.0.0.1:8787/ (loopback Host header only)
```

Lists and edits `docs/*.md`, `docs/*.json` and the live `tether.json` (JSON is
validated before saving; saves need the per-run CSRF token). `--notify` sends the
link to Telegram once at startup (a Telegram failure only logs a warning).

Login (optional on this machine, required for LAN/phone access with
`TETHER_ADMIN_LAN=1`): run `php tether/tether admin:set-password <username>` and
type the password (min 8 chars; stored hashed in `runtime/admin-credentials.json`).
Once set, the page asks for it on every new session. Without it the page only
answers on 127.0.0.1.

## Purge chat (delete messages)

```
php tether/tether system:purge                 # deletes recent messages (lookback 800)
php tether/tether system:purge --lookback=2000 # scan further back
```

How it works: Telegram bots can't "clear history" or list messages, but
`message_id`s are sequential. The purge sends a tiny probe to learn the latest
id, then deletes downward (`deleteMessage`). Messages < 48h old are removed (both
yours and the bot's); older ones can't be deleted by any bot and are skipped. It
stops after a run of non-deletable ids (past the 48h window). For anything the bot
can't reach, use the Telegram app's "Clear history".

## Version history (local git, no remote)

This folder is its own **local git repo** (`tether/.git`) so the scripts are never
lost. It is isolated from the parent project repo (which ignores `/tether/` via
`.git/info/exclude`), so it never appears as a submodule or change there.

```
cd tether
git status                 # only tracked source/docs show; runtime stays ignored
git add -f <file>          # the .gitignore here is '*', so force-add source files
git commit -m "v2: ..."    # snapshot a new version
git tag v2                 # optional milestone tag
git --no-pager log --oneline --decorate
```

Tracked: the scripts + docs (`*.php`, `*.sh`, `*.md`, `.gitignore`). NOT tracked
(runtime/state, regenerable): `tether.json`, `runtime/`, `logs/`, `inbox/`.
First snapshot is tagged `v1`.

## Stop / teardown (when you're done)

```
php tether/tether system:stop
```

Stops the listener in the container and on the host, then verifies it's gone.

Lifecycle note: the listener runs **detached** — `docker exec -d` inside the
`TETHER_APP_CONTAINER` container (or `nohup` on the host when unset). It is **not**
tied to the agent or a terminal, so **closing/stopping the agent does NOT stop it**. It
keeps running until you run `system:stop`, kill the process, or the container stops.
Manual stop without the script:

```
docker exec "$TETHER_APP_CONTAINER" pkill -f 'tether.*listen'   # container
pkill -f 'tether.*listen'                                # host fallback
```

## Channel

The polling channel lives inside this folder as `tether/tether.json` (fully
gitignored with everything else here). The agent writes the agent-owned fields;
`user_communications` is user-owned. Completed tasks are moved out of the channel
into `tether/runtime/finished_tasks.json` (append-only audit log).

## Setup

Put these in the project `.env` (already done if the listener works):

```
TELEGRAM_BOT_TOKEN=123456:abc...   # from @BotFather (coder bot)
TELEGRAM_CHAT_ID=123456789          # your chat/group id

# Optional dual-agent (supervisor) settings:
TELEGRAM_SUPERVISOR_BOT_TOKEN=789012:def...  # 2nd @BotFather bot, posts to same chat
TETHER_ROLE=coder                  # this window's role: coder (default) | supervisor | coach
TETHER_GRACE_SECONDS=60            # human-first grace before the supervisor may answer
TETHER_REMIND_SECONDS=1800         # throttle for the supervisor's "re-read the rules" nudge
TETHER_CODER_SELF_REMIND_SECONDS=3600  # how often the coder's poll wakes it to re-anchor on the rules
TETHER_REPORT_SECONDS=300          # report coder progress once a task runs this long, then every this often

# Optional coding-test coach settings (see "Coding test coach" below):
TELEGRAM_COACH_BOT_TOKEN=345678:ghi...   # dedicated @BotFather coach bot (isolated)
TELEGRAM_COACH_CHAT_ID=123456789         # coach chat id (can be the same chat or a separate one)
TELEGRAM_COACH_HANDLE=@<your_coach_bot>  # coach bot @handle (shared-group routing); defaults to @<your_coach_bot>
TETHER_CHANNEL_FILE=tether/coach_channel.json   # isolated channel for the coach window
```

## Unified CLI

Every operation is also exposed through ONE entry point:

```bash
php tether/tether list                  # all commands, grouped, with descriptions
php tether/tether <group>:<cmd> --help  # usage for one command (never runs it)
php tether/tether inbox:read --json     # examples
php tether/tether task:add "Do a thing"
php tether/tether state:write           # channel write, JSON via stdin
php tether/tether poll:run
php tether/tether human:message "hi"    # talk to the agent from the terminal
                                         # (same message shape as Telegram; picked
                                         #  up by inbox:read / the poll loop)
```

Architecture: `tether` (bin) -> `src/bootstrap.php` (PSR-4 autoloader, no Composer)
-> `src/Console/Kernel.php` dispatches commands registered in
`config/commands.php`; agents (roles/credentials/channels) are declared in
`config/agents.php`. Services live in `src/Services/` (ChannelStore,
TelegramClient, RoleContext), generic helpers in `src/Support/`. Tests:
`php tether/tests/run.php` (isolated channel, zero dependencies).

Migration status (MIGRATION COMPLETE): the CLI is the ONLY interface and every
command is implemented natively under `src/` — the legacy `tether/old/` folder
has been DELETED. Shared primitives live in `src/lib.php`, the autoloader in
`src/bootstrap.php`. Use `php tether/tether <group>:<cmd>` for everything.
Constraint: keep this folder zero-dependency; do not introduce a console
framework.

## Commands (run from repo root)

```bash
# Start the listener in the background (Telegram -> tether.json user_communications)
php tether/tether system:start

# Single test batch
php tether/tether system:listen --once

# Notify your chat with the current tether summary.
# Send EXACTLY ONE notify per cycle, AFTER the final channel write (no previews).
php tether/tether notify:send
php tether/tether notify:send --message="Custom text"

# Send an image (e.g. a screenshot the agent took). The caption is ONLY the
# literal --message (no Tasks/Next/Analysis appended), so ALWAYS pass a short
# description of what the image shows.
php tether/tether notify:send --photo=/abs/path/screenshot.png --message="What the screenshot shows"

# Quick check of unread messages (exit 2 = none, 0 = has unread)
php tether/tether inbox:read             # prints "<id>\t<text>[\t[image: <path>]]"
php tether/tether inbox:read --json      # {"has_unread":bool,"unread_count":int,"messages":[...]} (exit 2 = none)
php tether/tether inbox:read --all       # whole channel json
php tether/tether inbox:mark-read ID,ID  # mark ONLY these ids read (preferred)
php tether/tether inbox:mark-read all    # mark all unread read (use sparingly)

# Talk to the agent from the terminal (instead of Telegram)
php tether/tether human:message "here is a message" [--image=/abs/path.png]

# Status commands (@tasks / @pending / @completed): send a message that is
# just one of these and the LISTENER itself replies instantly — a one-line
# header, then EACH task as its own checklist-style message — works even while
# the agent is busy or the window is closed. Never written into the channel,
# so they do not gate task starts or wake the poll loop.
#   @tasks     -> queue (active + pending) + completed today with results
#   @pending   -> queue only (everything not completed)
#   @completed -> today's completed tasks with their results

# Task queue (channel `tasks` array + runtime/finished_tasks.json audit log)
php tether/tether task:list                              # show queue (* = active)
php tether/tether task:add "Describe the task" ["2nd"]   # enqueue pending, prints ids
php tether/tether task:start <id> [--status=working|analysing] [--force]
php tether/tether task:set <id[,id2]> <status> [--force] # atomic multi-transition
php tether/tether task:complete <id[,id2]> --result="what was done"  # log + remove
php tether/tether task:resolve <id> --answers='{"<qid>":"..."}'      # fold Q&A into task

# Relay a short note into the OTHER window's channel (coach <-> coder)
php tether/tether system:relay --to=coach --text="result/output"   # coder -> coach
php tether/tether system:relay --to=coder --text="a clarification" # coach -> coder
#   author is taken from this window's TETHER_ROLE; add --notify for a group ping

# Channel reset (clean slate via the same flock as every other writer)
php tether/tether state:reset                  # reset channel to clean state
php tether/tether state:reset --keep-agents    # keep supervisor/coder heartbeats
php tether/tether state:reset --keep-tasks     # keep the current tasks queue
php tether/tether state:reset --keep-user-comms # keep user_communications
php tether/tether state:reset --dry-run        # print what would be written, no write

# Health check (listener up? bot reachable? recent log errors?)
php tether/tether system:doctor
```

The legacy scripts (root entry points and the `old/` folder) have been
removed — the CLI above is the only entry point.

Task rules: only ONE task may be active (`analysing|working`); a task cannot
`start` while another is active OR a communication is open (`awaiting_user` /
unread message) — `--force` overrides. `complete` stamps `ended_at`, appends the
record (with `result`) to `finished_tasks.json`, and removes it from the channel.

## Dual-agent mode (coder + supervisor)

Open a SECOND agent window/session (Codex, Claude Code, Cursor) and kick it off with:

```
Read tether/docs/boot.supervisor.md and do exactly what it says.
```

Run that window with `TETHER_ROLE=supervisor` (set it in `.env`, or export it in
the window's shell). It follows its own loop rule,
`tether/docs/supervisor-polling.md` (the coder uses
`tether/docs/coder-polling.md`). It does NOT code, run tasks, deploy, or confirm
destructive actions — it only **answers the coder's open questions** once you've
had a grace window (default 60s) to reply, acts as a coding-rules sanity check,
serves as a **rules watchdog** (periodic "re-read the rules" nudge + rule-change
detection), and **reports coder progress** on long-running tasks.

How the answer flow stays safe:

- **Human always wins.** While any unread human message exists, the supervisor
stands down (the scripts refuse to answer). If you advise something after the
fact, the coder treats your message as the override.
- **Answer-only, never a ship-gate.** The supervisor cannot block the coder's
shipping/deploy.
- **Author-typed.** Every answer is appended with `author=supervisor` and the
question is stamped `answered_by=supervisor`, so it's always clear who replied
(your replies are `author=human`). The coder consumes a supervisor answer just
like a human reply.
- **One answer per question.** A question id is answered at most once.
- **Never CONFIRM/ABORT.** Destructive `dry_run` confirmations are human-only.

Supervisor commands (run from the supervisor window):

```bash
php tether/tether sup:cycle --json              # ONE call per poll cycle: pending+rules+remind+report+self-remind
php tether/tether sup:status                    # channel status, grace, heartbeats, open questions
php tether/tether sup:pending [--json]          # questions eligible to answer now (exit 2 = none)
php tether/tether sup:answer <qid> [--select=a] [--text="..."]  # answer ONE question (atomic) + notify via 2nd bot
php tether/tether sup:remind [--force]          # throttled nudge: coder, re-read the rules (anti-forgetting)
php tether/tether sup:rules-check [--peek]      # detect rule-file changes (exit 0 = changed, 2 = none)
php tether/tether sup:report [--force]          # report coder progress (git status + reasoning) when a task runs long
php tether/tether notify:send --role=supervisor --message="..."   # post via the supervisor bot directly
```

The rules watchdog keeps the coder honest over long sessions: `sup:remind` nudges it
to re-read your project rules file (`TETHER_PROJECT_RULES`, default `AGENTS.md`) / `docs/CODING_RULES.md` / `docs/boot.coder.md` on a throttle (default
30 min, `TETHER_REMIND_SECONDS`), and `sup:rules-check` fingerprints the rule files
(baseline in the gitignored `runtime/rules.fingerprint.json`) so a rule edit is flagged
instead of silently drifting. `sup:report` watches the active task and, once it has
run past the threshold (default 5 min, `TETHER_REPORT_SECONDS`), posts a status
update (task + elapsed, `git status`, latest reasoning) to Telegram every window
— outbound only, so it never interrupts the coder.

Only one human listener runs (the coder's `system:start` singleton); the supervisor
reads `tether.json` directly and never needs its own listener.

## Coding test coach (optional)

A fully isolated third role: a **coding-test coach** that lives in its own agent
window/session, its own Telegram bot, and its own channel file. It never writes code,
runs tasks, or touches the project — it reads screenshots of coding problems and
guides you through the thinking process. If no coach env vars are set, nothing
changes and the coder/supervisor behave exactly as before.

1. **Create the coach bot** with [@BotFather](https://t.me/BotFather): send
  `/newbot`, pick a name/handle (e.g. `@<your_coach_bot>`), and copy the token.
  Press Start on the new bot so it can message you.
2. **Get the coach chat id** the usual way (message the coach bot, then read the
  `chat.id` from `https://api.telegram.org/bot<token>/getUpdates`). It may be the
  same chat as the coder or a separate one.
3. **Add the env vars** to the project `.env` (gitignored — never commit tokens):

```
TETHER_ROLE=coach
TELEGRAM_COACH_BOT_TOKEN=345678:ghi...
TELEGRAM_COACH_CHAT_ID=<coach chat id>
TETHER_CHANNEL_FILE=tether/coach_channel.json
```

4. **Start the coach window** — open a SEPARATE agent window/session with the coach env
  vars exported and kick it off with:

```
Read tether/docs/boot.coach.md and do exactly what it says.
```

`system:start` then launches a SECOND listener (only when `TETHER_ROLE=coach` and
both coach credentials are present) on the coach bot, writing to
`tether/coach_channel.json` with its own Telegram offset file
(`tether/runtime/telegram_offset_coach.txt`) and PID file
(`tether/runtime/coach_listener.pid`) — so it never collides with the main listener.
The coach is a **live coding-test coach**: the human is tested with their screen
watched, so the coach analyses the screenshot, verifies the solution itself by
running throwaway code in `/tmp`, then posts an EVOLVING step-by-step build (type
this → press Run → expect this output) that looks like organic, live development,
and finishes with the full solution. The coach **tests locally and never delegates
to the coder, and never touches the project repo** (only `/tmp` scratch); it may
web-search to get the solution right. Stop just the coach with
`php tether/tether system:stop --coach` (leaves the main listener running).

### One shared group chat (coder + supervisor + coach together)

You can put all three bots in a single Telegram group instead of separate chats:
add every bot to the group, **disable privacy mode** for the coder and coach bots
via @BotFather (`/setprivacy` → Disable) so they receive plain messages, and set
both `TELEGRAM_CHAT_ID` and `TELEGRAM_COACH_CHAT_ID` to that group's id.

To keep the two bots from stepping on each other, inbound is **routed by
addressee** (only in group chats; private chats are unaffected):

- A message is "for the coach" when it **@mentions the coach handle**
  (`TELEGRAM_COACH_HANDLE`, default `@<your_coach_bot>`) or **replies to a coach
  message**. The coach listener acts only on those.
- The coder listener **skips** coach-addressed messages, so a coding-test
  screenshot you send to the coach never lands in the coder's task channel.

So in the shared group: send coding-test screenshots by mentioning/replying to
the coach bot, and everything else flows to the coder as usual.

### Coach ↔ coder messaging (relay)

In a live test the coach works alone — it tests in `/tmp` and never delegates
solving to the coder. `system:relay` remains available as a lightweight,
author-tagged message path between the two windows if you ever need it (e.g. a
one-off note), with channel targets override-able via `TETHER_COACH_CHANNEL` /
`TETHER_CODER_CHANNEL`:

```bash
php tether/tether system:relay --to=coach --text="..."   # coder -> coach
php tether/tether system:relay --to=coder --text="..."   # coach -> coder
```

## Reuse in another project

The folder is self-contained and portable — **no Composer dependency** (uses
cURL directly and a built-in `.env` parser; phpdotenv is used only if present).
To reuse:

1. Copy (or `git clone`) the whole `tether/` folder into the other project's root.
2. Add `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID` to that project's root `.env`.
3. The folder self-ignores via `tether/.gitignore` (`*`); optionally also add
  `/tether/` to that repo's local `.git/info/exclude`.
4. Run `php tether/tether system:start`. The first run creates the
  `tether/tether.json` channel and starts that project's listener. Each project
  has its own listener; start/stop never touch another project's.

Assumptions: PHP 8 CLI with the `curl` extension; repo root is the parent of
`tether/`; `.env` lives at that root; the channel (`tether.json`) lives in the tether folder.

## Files

- `tether` — the unified CLI entry point (`php tether/tether <group>:<cmd>`); PRIMARY interface
- `src/bootstrap.php` — PSR-4 autoloader for `src/` + loads `src/lib.php` (zero Composer)
- `src/` — kernel, commands, services (see "Unified CLI" above)
- `config/` — `commands.php` (command registry) + `agents.php` (roles/credentials/channels)
- `tests/run.php` — zero-dependency test harness for the CLI components
- `notes/` — work-product notes and reports (cost reports, analyses, social
  drafts, test credentials, `refactor-analysis.md`, `shots/` screenshots);
  NOT part of the protocol - safe to prune
- `tether.json` — the polling channel (agent fields + user_communications + tasks)
- `runtime/` — script-managed state: `finished_tasks.json` (audit log),
  `telegram_offset*.txt`, `rules.fingerprint.json`, poll/checklist/notify
  dedup state, pid files. NEVER hand-edit; scripts recreate what's missing
- `src/lib.php` — shared helpers (env load, channel IO, tasks, Telegram cURL, image up/download)
- `scripts/start.sh` — thin wrapper for `php tether/tether system:start` (kept for old setups)
- `scripts/stop.sh` — thin wrapper for `php tether/tether system:stop` (kept for old setups)
- `docs/` — the protocol docs:
  - `boot.coder.md` — the kickoff instructions the CODER reads on start
  - `boot.supervisor.md` — kickoff instructions for the SUPERVISOR window
  - `boot.coach.md` — kickoff instructions for the COACH window (sets up its env)
  - `coder-polling.md` — the CODER poll-loop rule (self-contained here)
  - `supervisor-polling.md` — the SUPERVISOR poll-loop rule (self-contained here)
  - `coach-polling.md` — the COACH poll-loop rule (guide-first; delegates code to the coder)
  - `channel-schema.json` — annotated schema of `tether.json` (read on demand, not kept in context)
  - `CODING_RULES.md` — universal code-quality principles (read on kickoff by all roles)
- `inbox/` — downloaded inbound images (`<update_id>.<ext>`); agent reads these to analyze
- `logs/` — daemon output (`listen.log`, `listen.out.log` raw stdout/stderr, `answer.daemon.log`, `listen-coach.log`)

## Images

- Inbound: when you send a photo/image to the bot, the listener downloads the
best resolution to `tether/inbox/<update_id>.<ext>` and the message entry gets
an `image` field with that local path. The agent reads that file to analyze it.
- Outbound: the agent sends a screenshot with `php tether/tether notify:send --photo=... --message="..."`.
The caption is only the literal `--message` (Tasks/Next/Analysis are never
appended to photos), so always include a description of what the image shows.

