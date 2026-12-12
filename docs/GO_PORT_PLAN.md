# Go port (done)

All phases below are complete: tether is one Go binary, PHP and Docker are
gone, and the contract tests (recorded from the PHP CLI) pass against the
binary. Kept as the record of how the port was done.

## Original plan

Goal: replace the PHP CLI with one self-contained `tether` binary per OS, so a
new user on Windows, macOS or Linux installs nothing else: no PHP, no php.ini,
no Docker. Behaviour stays the same; the port is gradual, so the loop keeps
working throughout.

## What stays the same

- The data contract: `tether.json` (channel), `runtime/*` (finished tasks,
  offsets, poll/notify state, heartbeats, admin login) and `logs/*`. The Go
  binary reads and writes the same files, so PHP and Go can run side by side
  during the port.
- Command names and flags (`inbox:read`, `state:write`, `task:*`, `poll:run`,
  `system:start`, ...), exit codes, and the JSON shapes the agent parses.
- The layout: a `tether/` folder (any name) inside the project, `.env` in the
  project root, the boot docs in `docs/`.

## How it runs during the port

`tether/tether` (the entry the agent calls) becomes a tiny launcher: if the Go
binary is present and the command is ported, it runs Go; otherwise it runs the
PHP code as today. Each phase moves commands over; nothing changes for the
agent or the docs until the last phase.

## Phases

| # | Work | Ported from (PHP lines) |
|---|---|---|
| 0 | Contract tests: run the same scenarios (channel edits, task lifecycle, poll results, inbox output) against PHP and Go and compare output. Golden files from today's PHP. | tests/run.php (480) |
| 1 | Core: `.env` loading, root/folder detection, channel store with a cross-OS file lock (flock / LockFileEx), JSON merge, Telegram HTTP client, logging. | lib.php core (~1,200) |
| 2 | Agent hot path: `inbox:read`, `state:write`, `task:*`, `notify:send` (incl. Telegram polls, photos), `poll:run` / `poll:once`, `human:message`. | ~1,900 |
| 3 | Daemons: `system:listen` (listener), `system:start` / `stop` / `doctor` / `preflight`. Detached processes natively on each OS (setsid on macOS/Linux, DETACHED_PROCESS on Windows); no PowerShell or nohup needed. | ~1,500 |
| 4 | Supervisor and the rest: `sup:*`, `system:auto-respond`, `system:relay`, `system:purge`, `state:reset`, voice notes (still uses local ffmpeg + whisper if installed). | ~1,700 |
| 5 | Admin page: built-in web server with the page embedded in the binary. | ~350 |
| 6 | Release: GitHub Actions builds macOS (arm64, x64), Linux (x64, arm64) and Windows (x64) binaries and runs the tests on all three OSes. Install becomes a one-line download per OS; docs switch to `tether/tether <cmd>` without `php`. PHP code and Docker are removed. | — |

## Effort and risks

- Size: ~8,000 lines of PHP, so roughly 6,000-8,000 lines of Go plus tests.
  About 6-8 focused sessions; phases 1-3 are most of it.
- Risks: exact output parity (the agent parses it; phase 0 guards this),
  Windows process handling and file locking (needs the Windows CI runner,
  since there is no Windows machine here), and Telegram edge cases (polls,
  images, voice) that only show up live.
- Go is already installed here (go1.27), so builds and tests run locally.

## Not changing

- Telegram bots, `.env` keys, the boot docs' rules, the agent workflow.
- Docker stays usable until phase 6, then becomes unnecessary.
