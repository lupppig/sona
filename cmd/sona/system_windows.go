//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	personalizeKey = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	runKey         = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue       = "Sona"
)

// systemDark reports whether Windows apps are set to the dark theme.
func systemDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, personalizeKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	light, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}

// startupCommand is the command Windows runs at sign-in, or "" if this
// executable can't be located.
func startupCommand() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return `"` + exe + `" -background`
}

// startupEnabled reports whether Sona is registered to start at sign-in.
func startupEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(runValue)
	return err == nil && v != ""
}

// setStartup registers or unregisters Sona to start at sign-in, for the
// current user only.
func setStartup(on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue(runValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	cmd := startupCommand()
	if cmd == "" {
		return errors.New("can't locate Sona's executable")
	}
	return k.SetStringValue(runValue, cmd)
}

// unregister removes what Sona registers with Windows outside its own
// folders: start at sign-in and the browser extension's host. Settings and
// the log are kept.
func unregister() error {
	return errors.Join(setStartup(false), unregisterBrowserHost())
}

// acquireSingleInstance returns false if another Sona is running. Two
// instances would fight over the same applications' routes.
func acquireSingleInstance() bool {
	name, _ := windows.UTF16PtrFromString(`Local\Sona.App`)
	_, err := windows.CreateMutex(nil, false, name)
	// The handle is deliberately kept open for the life of the process.
	return !errors.Is(err, windows.ERROR_ALREADY_EXISTS)
}

func showError(msg string) {
	text, _ := windows.UTF16PtrFromString(msg)
	title, _ := windows.UTF16PtrFromString("Sona")
	windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
}

var (
	dwmapi                    = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

// setDarkTitleBar matches the window's title bar to the app theme. It is
// cosmetic and fails silently on Windows builds without the attribute.
func setDarkTitleBar(hwnd uintptr, dark bool) {
	const dwmwaUseImmersiveDarkMode = 20
	var v int32
	if dark {
		v = 1
	}
	procDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&v)), unsafe.Sizeof(v))
}
