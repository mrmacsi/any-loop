# Capture-Window.ps1

Saves a PNG of one program's window, not the whole screen. Windows only
(Windows PowerShell 5.1 or PowerShell 7).

```
.\Capture-Window.ps1 <app> [output.png]
.\Capture-Window.ps1 -List
```

`<app>` is matched in this order:

1. **Process name**, with or without `.exe`: `chrome`, `ms-teams.exe`.
   Short aliases: `teams` → `ms-teams`, `edge` → `msedge`, `word` →
   `winword`, `vscode` → `code`.
2. **Any part of a window title**, case-insensitive: `"APS Core Team"`.

When a program has several windows, the one nearest the top is used.

`[output.png]` is optional; the default is
`Pictures\<process>-<yyyyMMdd-HHmmss>.png`. A relative path is taken from the
current folder; a missing folder is created.

`-List`, or no arguments, prints every process with a visible titled window
(no arguments also prints the usage line).

On success it prints one line: size, window title and the saved path.

```
1918x1038  Inbox - Outlook  ->  C:\Users\me\Pictures\olk-20261212-120501.png
```

If nothing matches: `No open window found for 'x'. Run with -List to see what
is open.` (exit code 1).

## How it works

- `SetProcessDPIAware` first, so sizes are real pixels on scaled displays.
- A minimised window is restored (`ShowWindow SW_RESTORE`) and given 700 ms
  to draw.
- The size comes from `GetWindowRect`; a zero size is an error.
- `PrintWindow` with `PW_RENDERFULLCONTENT` draws the window into a bitmap,
  so windows covering it do not matter (no screen copy).
- Graphics and Bitmap are disposed in a `finally` block.

## Running it

If scripts are blocked, run it once with:

```
powershell -ExecutionPolicy Bypass -File .\Capture-Window.ps1 -List
```

## Limitations

- `GetWindowRect` includes the invisible resize border Windows 10/11 draw
  around windows, so the PNG can have a thin transparent or black edge.
- Some apps that draw with hardware overlays (protected video, some games)
  capture as black.
- A restored window stays restored afterwards.
- Hidden windows (in the tray, cloaked on another virtual desktop) are not
  listed and cannot be captured.

## Tested

`test.ps1` runs on GitHub's Windows runner (real desktop) under both
PowerShell versions: alias (`edge`), name with `.exe`, title fragment,
default path, a minimised window, `-List`, no arguments, and an app that is
not running. Each PNG is checked for size and content.
