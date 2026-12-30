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

You need: a Telegram account, a coding agent (Claude Code, Codex or Cursor) and
a terminal. Nothing else.

### 1. Make a Telegram bot (once)

1. In Telegram, message `@BotFather`, send `/newbot` and follow the prompts.
   Copy the **token** it gives you (looks like `123456:ABC-...`).
2. Send any message (e.g. `hi`) to your new bot.
3. Open `https://api.telegram.org/bot<TOKEN>/getUpdates` in a browser (put your
   token in place of `<TOKEN>`) and copy the number after `"chat":{"id":`.
   That is your **chat id**.

### 2. Open a terminal in your project folder

tether lives inside a project, so start from that project's root folder, not
your home folder.

**Windows** (PowerShell): in File Explorer, Shift + right-click the project
folder and pick **Open in Terminal**. Or open PowerShell and go there:

```
cd ~\Desktop\myproject
```

(`~\Desktop` is `C:\Users\<you>\Desktop`. If it says the path does not exist,
your Desktop is synced to OneDrive: use `cd ~\OneDrive\Desktop\myproject`.)
No project yet? `mkdir myproject; cd myproject`.

**macOS / Linux**:

```
cd ~/path/to/myproject
```

Check where you are with `pwd`.

### 3. Install tether

**Windows** (PowerShell):

```
irm https://raw.githubusercontent.com/mrmacsi/any-loop/main/install.ps1 | iex
```

**macOS / Linux**:

```
curl -fsSL https://raw.githubusercontent.com/mrmacsi/any-loop/main/install.sh | sh
```

This downloads the right build for your computer into a `tether` folder in
your project (`tether.exe` on Windows, `tether` elsewhere, plus `docs/`).

It also adds a **`tether` command** to your PATH (Windows: your user PATH,
no admin needed; macOS/Linux: `~/.local/bin`, added to your shell profile).
Typed in a project folder (or any folder below it), `tether` runs that
project's own copy, so you never type `tether/tether` or `.\tether\tether`
(those still work). On macOS/Linux open a new terminal once after the first
install. Check it:

```
tether version
```

Any folder name works: `$env:TETHER_FOLDER="my-folder"` before the install on
Windows, or `... | sh -s -- my-folder` on macOS/Linux; then use that name
wherever this README says `tether/`.

### 4. Add your Telegram settings (`.env`)

`.env` goes in the **project root**, next to the `tether` folder (not inside
it). tether also uses it to find your project root.

```
myproject/
  .env          <- here
  tether/
  ...your code
```

**Windows**:

```
Copy-Item tether\.env.example .env
notepad .env
```

**macOS / Linux**:

```
cp tether/.env.example .env
nano .env
```

Set the two lines, then save:

```
TELEGRAM_BOT_TOKEN=123456:ABC-...
TELEGRAM_CHAT_ID=123456789
```

No quotes and no spaces around `=`. Never commit `.env` or paste the token
into a chat. If your project's `.gitignore` does not already list `.env`, add
it.

### 5. Check and start

```
tether check
```

It must end with `Result: READY`. If not, each `PROBLEM:` line comes with a
`FIX:` line. Without a `.env`, `version`, `list` and `tether check` still
run (preflight names the missing settings); everything that talks to Telegram
needs it.

Then start the Telegram listener:

```
tether start
```

It runs the preflight again, starts the listener in the background (running it
again never starts a second one) and ends with `Ready.`. `tether doctor` must
say `HEALTHY`; `tether stop` stops the listener.

`tether start` also starts the **mouse mover** (`awake`), which keeps the
computer from going idle while the agent works: every minute it moves the
mouse to a random spot on the main screen and keeps the display and system
awake. Turn it off with `TETHER_AWAKE=0` in `.env`; see
[Mouse mover](#mouse-mover-awake).

To have the listener and the mouse mover start by themselves after a reboot
or login:

```
tether autostart on
```

It registers a login item for this project, with no admin rights needed: a
LaunchAgent on macOS, the per-user Run registry key on Windows (a console
window shows for a moment at sign-in), and an autostart entry on Linux. Check it with
`tether autostart`; remove it with `tether autostart off`. The agent itself
(Claude Code, Codex, Cursor) still needs step 6 after a reboot.

### 6. Start the agent

Open Claude Code, Codex or Cursor **in the project root** and paste:

```
Read tether/docs/boot.coder.md and do exactly what it says.
```

From then on you talk to the agent from Telegram.

### Updating

From the project root:

```
tether update
```

It downloads the latest release for your computer, checks it against the
release checksums, swaps in the new program and docs, and keeps your `.env`,
messages, tasks, logs and settings. If the listener or the mouse mover was
running, it restarts them on the new version. Nothing updates by itself: it
only runs when you type it.

- `tether update check` only says whether a newer version exists.
- `tether version` shows the version you have.
- **Windows:** a running program cannot be overwritten, so the old
  `tether.exe` is renamed to `tether.exe.old` and deleted the next time
  tether runs. No reinstall, no admin rights.
- If an agent is running, tell it to re-read `tether/docs/boot.coder.md`
  afterwards (the docs may have changed).
- **Installed before v1.0.4?** Run the install command from step 3 once more
  (same folder; it keeps your data). That adds the plain `tether` command
  (and, for v1.0.2 and older, `update`). After that, `tether update` is all
  you need.

### Uninstalling

From the project root:

```
tether uninstall
```

It lists what it will remove and asks you to type `yes` (`--yes` skips the
question). Then it removes everything tether put on this computer:

- stops the listener and the mouse mover, and turns autostart off
- removes the Stop hook from `.claude/settings.local.json`
- uninstalls the voice tools that `tether voice` installed itself
- removes the `tether` command (and, on Windows, its PATH entry)
- deletes the tether folder (program, messages, tasks, logs, voice model)
- deletes `.env` when it holds only tether settings (`--keep-env` keeps it)

Your project's own files are never touched. Anything it did not install
(for example an ffmpeg you installed yourself) is kept and named at the end
with the command to remove it. Optional: in Telegram, message `@BotFather`,
send `/deletebot` and pick the bot, if you no longer need it.

### Only you can give orders (owner lock)

The listener takes orders only from your own Telegram account. Anyone else
who finds the bot and writes to it gets no reply at all, nothing runs, and
you get one alert naming them (at most once every 6 hours per person). Poll
votes from anyone else are ignored too.

In a private chat with the bot this is automatic: the chat id is your user
id. If `TELEGRAM_CHAT_ID` is a group (a negative id), set
`TELEGRAM_OWNER_ID` to your own user id (several ids: comma list), or anyone
in the group can give orders. `tether doctor` shows whether the lock
is on.

### The listener restarts itself (watchdog)

If the listener crashes or its process gets killed, it starts again by
itself within seconds and tells you on Telegram. If it keeps crashing, you
get one more message after 5 crashes in a row, and it keeps retrying every
minute. `tether stop` stops it for good (until `tether start`). Turn
the watchdog off with `TETHER_WATCHDOG=0` in `.env`.

### No message goes unanswered

The agent only notices a new message while it is waiting for one
(`tether poll`). So that it can never forget to wait again after a task,
`tether start` adds a Stop hook to the project's
`.claude/settings.local.json`: when the agent tries to go idle while the loop
is open and nothing is waiting, the hook sends it back to waiting. It lets the
agent stop after `@close`, `tether stop`, or when no loop has run for 12 hours.
Turn it off with `tether hook off` (back on: `tether hook on`).
The hook loads when the agent session starts.

As a backup, if a message stays unread for 10 minutes while nothing is
waiting, the listener tells you once on Telegram, so you know the agent is
busy or stopped instead of wondering why there is no reply.

### One bot per running computer/project

Telegram lets only one listener read a bot at a time. If tether runs on two
computers or in two projects at once, give each its own bot (its own `.env`),
or run `tether stop` on the other one first. Two listeners on one bot fight
each other (Telegram `409` errors) and messages arrive late.

### Troubleshooting

- **`tether` is not recognized / command not found**: open a new terminal
  (the PATH change applies to new ones), or run the install command once
  more. Until then `.\tether\tether` (Windows) or `tether/tether` works.
- **`No tether folder found here or above`**: you are outside the project.
  `cd` to the folder that holds `tether\` and `.env` (or any folder inside it).
- **`TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID missing`**: `.env` is not in the
  project root, or the names are misspelled.
- **Windows Defender quarantined `tether.exe`** ("Suspicious Behavior",
  "executes commands from an attacker"): tether takes commands over
  Telegram, and with autostart on it also starts itself at sign-in, which is
  how remote-access malware behaves; tether is not code-signed. Install it
  again (the install command above), start it with `tether start`, and leave
  autostart off on Windows (`tether autostart on` asks for `--yes` there).
  You can report the file as a false positive at
  https://www.microsoft.com/wdsi/filesubmission ("Incorrectly detected").
- **Messages arrive late, `409` in `tether/logs/listen.log`**: another
  computer or project is reading the same bot (see above).

## How it works

- The **listener** (`system:listen`, started by `tether start`) fetches your
  Telegram messages into `tether/tether.json`, the channel file.
- The **agent** runs `tether poll`, which waits until something
  needs it (a message, a queued task, a periodic self-check) and returns.
- The agent replies with `tether notify`, asks with polls, and
  tracks work with `tether/tether task:*` (each task gets its own Telegram
  message that is ticked when done).

The rules the agent follows are in `tether/docs/` (start at `boot.coder.md`).

## Mouse mover (awake)

Started by `tether start` unless `TETHER_AWAKE=0` is in `.env`. Every
interval (default 1 minute) it moves the mouse to a random spot on the
primary screen, and while it runs the display and system do not sleep. It
only moves by default; with `TETHER_AWAKE_CLICK=1` it also clicks, but only
on empty desktop (never on a window or the taskbar/Dock; when unsure it does
not click). Every move and click is logged to `tether/logs/awake.log`.

```
tether awake status                 # running? (exit 0 yes, 2 no)
tether awake stop                   # stop it
tether awake [click] [interval=30s]        # start it by hand
tether awake run [click] [interval=30s]    # run it in this terminal
```

It stops by itself when you move the mouse into the **top left corner** of
the main screen (within 5 px).

**Stopping tether:** `tether stop` in a terminal asks `Stop the mouse mover
(awake) too? [Y/n]`. `--awake=stop` or `--awake=keep` answers in advance;
without a terminal (an agent running it) it is left running. When you end
the loop with `@close`, the agent asks you first (tap a button).

**macOS:** allow the app that runs tether (Terminal, iTerm, Claude, Cursor)
under System Settings > Privacy & Security > **Accessibility**. Without it
the pointer still moves but macOS does not count it as activity, and clicks
are off. **Linux:** needs an X11 session (not Wayland). Details,
limitations and the standalone program: [tools/awake/README.md](tools/awake/README.md).

## Commands

Every everyday command is one word. `tether list` shows them all; add
`--help` to any of them. The long names (`system:start`, `voice:setup`, ...)
still work, and so does a group plus a word (`tether awake stop`).

```
tether start                 # start the listener (and the mouse mover)
tether stop                  # stop the listener
tether update                # update to the latest release, restart, show status
tether status                # one-screen status (same as @status)
tether autostart on|off      # start by itself at login
tether doctor                # check the Telegram connection
tether check                 # check the setup before starting
tether voice                 # voice notes -> text on this computer (voice check)
tether awake                 # mouse mover: awake | awake stop | awake status
tether hook on|off|status    # Stop hook: keeps the agent waiting for messages
tether send <machine> "text" # message the agent on another computer
tether notify "text"         # send a Telegram message [--photo=PATH|--document=PATH]
tether inbox                 # unread messages [--json|--all|--peek]
tether tasks | add | done    # task queue: show, add, complete
tether message "text"        # talk to the agent from the terminal
tether purge                 # delete the bot's recent chat messages
tether uninstall             # remove tether and everything it installed
```

For agents: `tether poll` waits for the next message,
`printf '%s' '<json>' | tether write` updates status, questions and next steps,
`tether mark <id>` marks a message read.

Status commands: send just `@tasks`, `@pending` or `@completed` to the bot and
the listener answers right away with one message per task, even while the agent
is busy. Send `@status` for one card with the listener, mouse mover, agent
(last poll), current and last task, battery, free disk, git state and
autostart; `tether status` shows the same card in the terminal.

### Send a prompt directly to Claude Code Desktop

Open the intended session in Claude Desktop's **Code** view on macOS or
Windows and leave its **Prompt** field empty. Send a text message to your
Telegram bot:

```text
/type Run the project tests and summarize the result.
```

Tether fills the Prompt field and clicks **Send**. The bot confirms the
submission. Claude's answer appears in Claude Desktop. In a group chat,
configure `TELEGRAM_OWNER_ID`. If you share a bot across computers, send
`@machine /type <message>` with your machine's tag before the command.
To send plain `/type` to a default computer, set `TETHER_TYPE_MACHINE` to
that computer's `TETHER_MACHINE` name in its `.env`.

Run tether in your signed-in desktop session. On macOS, grant Accessibility
to the app that runs tether (for example Terminal) in **System Settings →
Privacy & Security → Accessibility**. On Windows, keep Claude Desktop open
on the unlocked desktop. If tether asks you to bring it to the foreground,
select the Claude window and resend the command. This feature targets the
English-language Claude Desktop Code view.

Images: send a photo and the listener saves it to `tether/inbox/` and tells the
agent where. The agent sends screenshots with `tether notify --photo=PATH
--message="what it shows"`.

Voice notes: send a voice message and the agent gets it as text. It is
turned into text on your own computer (whisper.cpp), nothing is uploaded.
Set it up once per computer:

```
tether voice
```

It downloads the speech model (`--model=small` for better accuracy, about
470 MB; default `base`, about 140 MB), installs whisper.cpp and ffmpeg with
Homebrew on macOS, downloads whisper.cpp on Windows (ffmpeg there:
`winget install --id Gyan.FFmpeg -e`), and ends with a test run. Until it is
set up, a voice note still reaches the agent as an audio file and you get a
message saying how to fix it. `tether voice check` shows what is
there. Language is detected by itself (`TETHER_WHISPER_LANG=en` to fix it).

Files: send any file (document, PDF, zip, video, up to Telegram's 20 MB for
bots) and the listener saves it to `tether/inbox/` and gives the agent its
path. To get a project file back, send `@file <path or name>` (for example
`@file README.md` or `@file docs/guide.md`): the listener sends it right away,
even while the agent is busy. Only files inside the project folder are sent,
up to 50 MB, and never secrets (`.env`, keys, certificates, `.git`).

## Admin page

```
tether admin:serve [--host=127.0.0.1] [--port=8787] [--notify]
```

Opens a local page (http://127.0.0.1:8787/) to view and edit `docs/*.md`,
`docs/*.json` and the live `tether.json` (JSON is validated before saving).
`--notify` sends the link to Telegram. For access from a phone on the same
Wi-Fi, set a login with `tether admin:set-password <username>` (type the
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
`tether start` then also runs the coach listener; `tether stop --coach` stops
only that one. All bots can share one Telegram group: messages that mention or
reply to the coach go to the coach, everything else to the coder.
`tether relay --to=coach|coder --text="..."` passes a note between the windows.

## Settings (.env)

| Key | What |
|---|---|
| `TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID` | Coder bot and chat (required) |
| `TELEGRAM_OWNER_ID` | Telegram user id(s) allowed to give orders; only needed for a group chat |
| `TELEGRAM_SUPERVISOR_BOT_TOKEN`, `TELEGRAM_SUPERVISOR_HANDLE` | Optional supervisor bot |
| `TELEGRAM_COACH_BOT_TOKEN`, `TELEGRAM_COACH_CHAT_ID`, `TELEGRAM_COACH_HANDLE` | Optional coach bot |
| `TETHER_ROLE` | This window's role: `coder` (default), `supervisor`, `coach` |
| `TETHER_CODER_SELF_REMIND_SECONDS` | How often the coder's poll re-anchors it on the rules (default 3600) |
| `TETHER_GRACE_SECONDS`, `TETHER_REMIND_SECONDS`, `TETHER_REPORT_SECONDS` | Supervisor timings (30 / 1800 / 300) |
| `TETHER_PROJECT_RULES` | Your project's rules file the agents follow (default `AGENTS.md`) |
| `TETHER_ROOT`, `TETHER_DIR`, `TETHER_CHANNEL_FILE` | Override the project root, the state folder, the channel file |
| `TETHER_WHISPER_LANG` | Voice note language, e.g. `en`, `tr` (default `auto`) |
| `TETHER_WHISPER_BIN`, `TETHER_WHISPER_MODEL`, `TETHER_FFMPEG_BIN` | Use these programs/model for voice notes instead of looking for them |
| `TETHER_BUTTONS` | `0` = ask questions as Telegram polls instead of answer buttons (default buttons) |
| `TETHER_WATCHDOG` | `0` = do not restart the listener after a crash (default on) |
| `TETHER_AWAKE` | `0` = do not start the mouse mover with `tether start` (default on) |
| `TETHER_AWAKE_INTERVAL` | Time between mouse moves, e.g. `30s`, `2m` (default `1m`) |
| `TETHER_AWAKE_CLICK` | `1` = also click, only on empty desktop (default off) |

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
