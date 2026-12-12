# awake

Keeps a computer from going idle. At each interval it moves the mouse to a
random spot on the primary screen, and while it runs it asks the OS not to
sleep or blank the display. It can also click, but only on empty desktop.

Windows, macOS and Linux (X11), on amd64 and arm64. No Go packages beyond the
standard library; the OS code lives in `internal/awake/platform_<os>.go`.

tether starts it for you (`system:start`); see the main README. This folder
is the standalone program.

## Usage

```
awake [click] [interval=DURATION]
```

| Argument | Meaning |
|---|---|
| (none) | move the mouse every minute, no clicks |
| `click` | also click after each move, only on empty desktop |
| `interval=30s` | time between moves (`30s`, `2m`, `1h`; at least `1s`, default `1m`) |
| `help` | print usage |

It stops on **Ctrl+C**, or when you move the mouse into the **top left corner**
of the primary screen (within 5 px). If the pointer is already in the corner
at start-up, the corner counts only after it has left once.

Every move (from and to) and every click or skipped click is written, with a
timestamp, to the console and to `mouse.log` in the current folder:

```
2026-12-12 12:01:22 move from (640,400) to (528,116)
2026-12-12 12:01:22 click at (528,116)
2026-12-12 12:01:27 click skipped at (991,172): a window is under the point and its type is unknown
```

## Build

Go 1.22 or newer, from the repository root.

Windows and Linux (any machine, no C compiler needed):

```
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o awake.exe ./tools/awake
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o awake.exe ./tools/awake
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -o awake     ./tools/awake
CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -o awake     ./tools/awake
```

macOS (on a Mac with the Xcode command line tools, `xcode-select --install`;
the mouse is driven through Apple's CoreGraphics, which needs cgo):

```
CGO_ENABLED=1 GOARCH=arm64 go build -o awake ./tools/awake
CGO_ENABLED=1 GOARCH=amd64 go build -o awake ./tools/awake
```

A macOS build made without cgo (e.g. cross-compiled from Linux) runs but
reports that it has no mouse control.

## Permissions

- **macOS:** System Settings > Privacy & Security > **Accessibility**: allow
  the terminal (or tether) that runs `awake`. Without it, macOS ignores
  synthetic mouse events: the cursor is still moved (warped) but that does not
  count as activity, and `click` never clicks. Sleep prevention (power
  assertions) needs no permission.
- **Windows:** none. It cannot move the mouse over a window of a program
  running as administrator unless `awake` also runs as administrator (UIPI);
  the log then shows the error.
- **Linux:** access to the X display (`DISPLAY`, and `XAUTHORITY` or
  `~/.Xauthority` when the server needs a cookie), which a normal desktop
  session already has.

## How it works

| | Move | Keep awake | "Empty desktop" check for `click` |
|---|---|---|---|
| Windows | `SendInput` absolute move (counts as input), then `SetCursorPos` to the exact pixel | `SetThreadExecutionState(ES_CONTINUOUS \| ES_SYSTEM_REQUIRED \| ES_DISPLAY_REQUIRED)` | top-level window under the point is the desktop (`Progman`/`WorkerW`) **and** UI Automation reports the desktop list there, not an icon |
| macOS | posted mouse-moved event (`CGEventPost`) | IOKit assertions against idle display and system sleep | point is inside the screen's visible area (not menu bar or Dock) and no on-screen window or desktop widget covers it |
| Linux X11 | XTEST fake motion (counts as input; falls back to `WarpPointer`) | X screen saver reset every 30 s, plus a `systemd-inhibit` idle/sleep lock when available | pointer is over the bare root window, or over a window typed `_NET_WM_WINDOW_TYPE_DESKTOP`; docks, panels, menus, apps and anything unidentified are skipped |

Before clicking it also checks that the pointer is still exactly where it was
moved; if you moved it in between, the click is skipped. When any check
fails or cannot tell, there is no click.

The primary screen is the main display on Windows and macOS, and the RandR
primary monitor on X11 (the whole X screen if none is set). Targets stay 50 px
from the edges, so a move never lands in the stop corner.

## Limitations

- **Linux needs X11.** Wayland sessions are refused (pick an "on Xorg" session
  at login). XWayland cannot move the real pointer.
- **Linux desktop environments** that run their own idle timers (GNOME, KDE)
  reset them on each XTEST move, but blank the screen if their timeout is
  shorter than the interval: keep the interval below it.
- **macOS click** on an empty spot makes Finder the active app. With "Click
  wallpaper to reveal desktop" set to *Always*, a click hides all windows.
- **macOS desktop icons** are not separate windows, so a click can select a
  desktop icon (a single click only selects it, nothing opens).
- **Windows:** clicks are skipped when UI Automation is not available.
- The corner stop is checked every 200 ms; a very quick flick through the
  corner can be missed.
- Remote desktop and locked screens: moves on a locked screen do not unlock
  it, and some remote sessions ignore synthetic input.

## Tested

| Platform | What was run |
|---|---|
| Linux X11 (arm64, Xvfb in Docker) | unit tests; moves land where logged; click on bare desktop (button events seen by `xev`); no click over an app window; click on a desktop-typed window; move-only mode; corner stop; Ctrl+C; bad `DISPLAY`; bad arguments |
| macOS (arm64, real Mac) | screen size, cursor position, menu bar/Dock/window detection, visible-area check, sleep assertions taken and released, and one real move (the pointer landed on the logged target). No click was made |
| Windows (amd64, GitHub's hosted Windows runner, real desktop session) | moves land exactly where logged; with all windows minimised, `click` clicked the empty desktop (UI Automation check passed); over a terminal window every click was skipped. Runs on every push (`.github/workflows/windows-desktop.yml`) |
| Windows arm64, Linux amd64, macOS amd64 | builds and `go vet` only (same code as the tested architecture) |

Not tested on a real machine: a Windows PC you sit at (only the hosted
runner), skipping a desktop **icon** on Windows (the runner desktop had none
under the points tried), a Linux desktop environment (GNOME/KDE) instead of a
bare X server, and macOS clicks (the Mac test moved the pointer but did not
click).
