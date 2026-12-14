//go:build windows

package commands

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// removeUserPath takes dir off the user PATH in the registry and tells
// running programs the environment changed.
func removeUserPath(dir string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, typ, err := k.GetStringValue("Path")
	if err != nil {
		return false
	}
	var keep []string
	for _, p := range strings.Split(v, ";") {
		if p != "" && !strings.EqualFold(strings.TrimRight(p, `\`), strings.TrimRight(dir, `\`)) {
			keep = append(keep, p)
		}
	}
	nv := strings.Join(keep, ";")
	if nv == strings.Trim(v, ";") {
		return false
	}
	if typ == registry.EXPAND_SZ {
		err = k.SetExpandStringValue("Path", nv)
	} else {
		err = k.SetStringValue("Path", nv)
	}
	if err != nil {
		return false
	}
	env, _ := windows.UTF16PtrFromString("Environment")
	var result uintptr
	windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW").Call(
		0xffff, 0x001A, 0, uintptr(unsafe.Pointer(env)), 0x0002, 1000, uintptr(unsafe.Pointer(&result)))
	return true
}

// deleteLater removes dirs from a hidden helper once this process (and the
// launcher that started it) have exited, since a running program cannot be
// deleted on Windows. A plain, readable PowerShell script; it retries while
// files are still in use.
func deleteLater(dirs []string) error {
	quoted := make([]string, len(dirs))
	for i, d := range dirs {
		quoted[i] = "'" + strings.ReplaceAll(d, "'", "''") + "'"
	}
	script := "Start-Sleep -Seconds 3; foreach ($d in @(" + strings.Join(quoted, ",") + ")) { " +
		"for ($i = 0; $i -lt 30 -and (Test-Path -LiteralPath $d); $i++) { " +
		"try { Remove-Item -LiteralPath $d -Recurse -Force -ErrorAction Stop } catch { Write-Output ('retry ' + $d + ': ' + $_.Exception.Message) }; " +
		"if (Test-Path -LiteralPath $d) { Start-Sleep -Seconds 1 } }; " +
		"if (Test-Path -LiteralPath $d) { Write-Output ('left ' + $d) } else { Write-Output ('deleted ' + $d) } }"
	log, err := os.OpenFile(filepath.Join(os.TempDir(), "tether-uninstall.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer log.Close()
	exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(exe)
	cmd.Dir = os.TempDir()
	cmd.Stdout, cmd.Stderr = log, log
	const createNoWindow, createNewProcessGroup = 0x08000000, 0x00000200
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow | createNewProcessGroup,
		CmdLine:       `"` + exe + `" -NoProfile -NonInteractive -Command "` + script + `"`,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
