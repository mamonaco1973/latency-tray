//go:build windows

package winutil

import (
	"errors"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// SingleInstance takes a named mutex in the user's session (Local\).
// already is true when another instance holds it.
func SingleInstance(url string) (release func(), already bool, err error) {
	name, err := windows.UTF16PtrFromString(`Local\` + AppName + "-" + ID(url))
	if err != nil {
		return nil, false, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h)
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	return func() { windows.CloseHandle(h) }, false, nil
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// RunEntry is the HKCU ...\Run value for one URL.
type RunEntry struct {
	Name    string // value name
	Command string // quoted exe path and arguments
}

// NewRunEntry builds the entry that restarts this exe with args.
func NewRunEntry(url string, args []string) (*RunEntry, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	parts := []string{syscall.EscapeArg(exe)}
	for _, a := range args {
		parts = append(parts, syscall.EscapeArg(a))
	}
	return &RunEntry{Name: AppName + "-" + ID(url), Command: strings.Join(parts, " ")}, nil
}

// Enabled reports whether the value exists.
func (r *RunEntry) Enabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(r.Name)
	return err == nil
}

// SetEnabled writes or deletes the value under HKCU.
func (r *RunEntry) SetEnabled(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if on {
		return k.SetStringValue(r.Name, r.Command)
	}
	if err := k.DeleteValue(r.Name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// Open hands a URL or folder path to the Windows shell.
func Open(target string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

// Alert shows a message box (the exe has no console).
func Alert(title, msg string) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(msg)
	windows.MessageBox(0, m, t, windows.MB_OK|windows.MB_ICONINFORMATION)
}
