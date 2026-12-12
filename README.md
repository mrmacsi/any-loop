# any-loop — Telegram bridge for coding agents (local only)

Talk to your coding agent (Claude Code, Codex, Cursor) from Telegram. The agent
keeps working in your project; you send it tasks, answer its questions (tap a
poll or type a reply) and get its results on your phone.

tether is **one small program** (`tether`, `tether.exe` on Windows) that lives
in a `tether/` folder inside your project. Nothing else to install: no PHP,
Python, Node or Docker. The folder ignores itself in git (`tether/.gitignore`
is `*`), so it never ends up in your project's commits, and your project never
needs it to build or run.

## Install (first time, any OS)

**1. Make a Telegram bot** (once): in Telegram, message `@BotFather`, send
`/newbot`, and copy the token it gives you. Then send any message (e.g. `hi`) to
your new bot, open `https://api.telegram.org/bot<TOKEN>/getUpdates` in a
browser, and copy `"chat":{"id":...}`. That number is your chat id.

**2. Add tether to your project.** In a terminal, from your project's root folder:

macOS / Linux:

```
curl -fsSL https://raw.githubusercontent.com/mrmacsi/any-loop/main/install.sh | sh
```

Windows (PowerShell):

```
irm https://raw.githubusercontent.com/mrmacsi/any-loop/main/install.ps1 | iex
```

While the repository is private, those URLs need a GitHub login: install the
[GitHub CLI](https://cli.github.com), run `gh auth login`, then use
`gh api repos/mrmacsi/any-loop/contents/install.sh -H "Accept: application/vnd.github.raw" | sh`
(Windows: `... contents/install.ps1 ... | iex`).

This downloads the right build for your computer into `./tether`. Any folder
name works: `sh -s -- my-folder` on macOS/Linux, or `$env:TETHER_FOLDER="my-folder"`
first on Windows; then use that name wherever this README says `tether/`.

**3. Add your Telegram settings.** Create `.env` in your project root (template:
`tether/.env.example`):

```
TELEGRAM_BOT_TOKEN=<token from step 1>
TELEGRAM_CHAT_ID=<chat id from step 1>
```

Never commit `.env` or paste the token into chat. If your project's `.gitignore`
does not already list `.env`, add it.

**4. Start and check it** (on Windows write `.\tether\tether` instead of `tether/tether`):

```
tether/tether system:start
tether/tether system:doctor
```

`system:start` runs a preflight, starts the Telegram listener in the
background (running it again never starts a second one) and ends with
`Ready.`; `system:doctor` must say `HEALTHY`. `tether/tether system:stop` stops
the listener.

**5. Start the agent.** Open Claude Code, Codex or Cursor in the project root and
paste:

```
Read tether/docs/boot.coder.md and do exactly what it says.
```

From then on you talk to the agent from Telegram.

**Updating:** run the install command again. It replaces the program and the
docs and keeps your messages, tasks, logs and settings. Check the version with
`tether/tether version`.

**One bot per running project.** Telegram lets only one listener read a bot at
a time. If two projects run at once, give each its own bot (its own `.env`), or
stop the other project's listener first. Two listeners on one bot fight each
other (Telegram `409` errors) and messages arrive late.

## How it works

- The **listener** (`system:listen`, started by `system:start`) fetches your
  Telegram messages into `tether/tether.json`, the channel file.
- The **agent** runs `tether/tether poll:run`, which waits until something
  needs it (a message, a queued task, a periodic self-check) and returns.
- The agent replies with `tether/tether notify:send`, asks with polls, and
  tracks work with `tether/tether task:*` (each task gets its own Telegram
  message that is ticked when done).

The rules the agent follows are in `tether/docs/` (start at `boot.coder.md`).

## Commands

`tether/tether list` shows every command; add `--help` to any of them.

```
tether/tether system:start | system:stop | system:doctor | system:preflight
tether/tether inbox:read [--json|--all|--peek]      # unread messages (exit 2 = none)
tether/tether notify:send "text" [--photo=PATH|--document=PATH] [--role=supervisor]
tether/tether poll:run | poll:once                  # the agent's wait loop
tether/tether task:list | task:add | task:start | task:set | task:complete | task:resolve
printf '%s' '<json>' | tether/tether state:write    # agent status, questions, next steps
tether/tether human:message "text"                  # talk to the agent from the terminal
tether/tether system:purge                          # delete the bot's recent chat messages
```

Status commands: send just `@tasks`, `@pending` or `@completed` to the bot and
the listener answers right away with one message per task, even while the agent
is busy.

Images: send a photo and the listener saves it to `tether/inbox/` and tells the
agent where. The agent sends screenshots with `notify:send --photo=PATH
--message="what it shows"`. Voice notes are transcribed when a local
whisper.cpp and ffmpeg are installed (`TETHER_WHISPER_BIN`, `TETHER_WHISPER_MODEL`).

## Admin page

```
tether/tether admin:serve [--host=127.0.0.1] [--port=8787] [--notify]
```

Opens a local page (http://127.0.0.1:8787/) to view and edit `docs/*.md`,
`docs/*.json` and the live `tether.json` (JSON is validated before saving).
`--notify` sends the link to Telegram. For access from a phone on the same
Wi-Fi, set a login with `tether/tether admin:set-password <username>` (type the
password, 8+ characters, stored hashed) and run with `TETHER_ADMIN_LAN=1` and
`--host=0.0.0.0`.

## Supervisor (optional second agent)

A second agent window can answer the coder's questions when you are away. Run
it with `TETHER_ROLE=supervisor` and kick it off with:

```
Read tether/docs/boot.supervisor.md and do exactly what it says.
```

It answers open questions only after you had a grace window to reply (default
30 s, `TETHER_GRACE_SECONDS`) or right away when you address it
(`@supervisor ...`), reminds the coder to re-read its rules
(`TETHER_REMIND_SECONDS`), flags rule-file changes, and posts progress reports
while the coder works (`TETHER_REPORT_SECONDS`). You always win: while any of
your messages is unread, it stands down. Its answers are tagged
`author=supervisor`. A second bot (`TELEGRAM_SUPERVISOR_BOT_TOKEN`) makes its
posts visibly separate; without one it uses the coder bot. Its loop is one call
per cycle: `tether/tether sup:cycle --json` (see `tether/docs/boot.supervisor.md`).

## Coding-test coach (optional)

A separate, isolated window that reads screenshots of coding problems and
coaches you through them. It has its own bot and channel:

```
TETHER_ROLE=coach
TELEGRAM_COACH_BOT_TOKEN=...
TELEGRAM_COACH_CHAT_ID=...
TELEGRAM_COACH_HANDLE=@your_coach_bot
TETHER_CHANNEL_FILE=tether/coach_channel.json
```

Kick it off with `Read tether/docs/boot.coach.md and do exactly what it says.`
`system:start` then also runs the coach listener; `system:stop --coach` stops
only that one. All bots can share one Telegram group: messages that mention or
reply to the coach go to the coach, everything else to the coder.
`system:relay --to=coach|coder --text="..."` passes a note between the windows.

## Settings (.env)

| Key | What |
|---|---|
| `TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID` | Coder bot and chat (required) |
| `TELEGRAM_SUPERVISOR_BOT_TOKEN`, `TELEGRAM_SUPERVISOR_HANDLE` | Optional supervisor bot |
| `TELEGRAM_COACH_BOT_TOKEN`, `TELEGRAM_COACH_CHAT_ID`, `TELEGRAM_COACH_HANDLE` | Optional coach bot |
| `TETHER_ROLE` | This window's role: `coder` (default), `supervisor`, `coach` |
| `TETHER_CODER_SELF_REMIND_SECONDS` | How often the coder's poll re-anchors it on the rules (default 3600) |
| `TETHER_GRACE_SECONDS`, `TETHER_REMIND_SECONDS`, `TETHER_REPORT_SECONDS` | Supervisor timings (30 / 1800 / 300) |
| `TETHER_PROJECT_RULES` | Your project's rules file the agents follow (default `AGENTS.md`) |
| `TETHER_ROOT`, `TETHER_DIR`, `TETHER_CHANNEL_FILE` | Override the project root, the state folder, the channel file |

Settings already in the environment win over `.env`.

## Working on any-loop itself

Needs Go (see `go.mod`). The program is in `cmd/tether` and `internal/`:

```
go build -o tether ./cmd/tether     # tether.exe on Windows
go test ./...
```

To run a development build against a project, put the checkout (or just the
built binary plus `docs/`) in that project's `tether/` folder. `contract/` holds
behaviour tests: scripted sessions, including a fake Telegram API, whose
expected output was recorded from the original PHP version, so changes that
alter what users or agents see show up as a diff. Push a tag like `v1.2.3` to
build releases for macOS, Linux and Windows (`.github/workflows/release.yml`).
