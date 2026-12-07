//go:build windows && (amd64 || arm64)

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/lupppig/sona/cmd/sona/internal/browser"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// browserHostKeys are where Chromium-based browsers look up native
// messaging hosts for the current user. Chrome documents its own key;
// Edge, Brave and Chromium use the same layout under their own names.
// Writing a key for a browser that isn't installed is harmless.
var browserHostKeys = []string{
	`Software\Google\Chrome\NativeMessagingHosts\` + browser.HostName,
	`Software\Microsoft\Edge\NativeMessagingHosts\` + browser.HostName,
	`Software\BraveSoftware\Brave-Browser\NativeMessagingHosts\` + browser.HostName,
	`Software\Chromium\NativeMessagingHosts\` + browser.HostName,
}

// sonaDataDir is %LOCALAPPDATA%\Sona, which only the user can access.
func sonaDataDir() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, "Sona")
	return dir, os.MkdirAll(dir, 0o700)
}

// browserSocketPath is where the app listens for browser hosts.
func browserSocketPath() (string, error) {
	dir, err := sonaDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "browser.sock"), nil
}

// isBrowserHostLaunch reports whether a browser started this process as
// its native messaging host: browsers pass the calling extension's origin
// as the first argument (and on Windows a --parent-window flag).
func isBrowserHostLaunch(args []string) bool {
	return len(args) > 1 && strings.HasPrefix(args[1], "chrome-extension://")
}

// runBrowserHost relays between the browser on stdin and stdout and the
// app, until the browser disconnects. It returns the exit code.
func runBrowserHost(args []string) int {
	if args[1] != browser.AllowedOrigin {
		// The host manifest only allows Sona's extension; this is a
		// second line of defence.
		fmt.Fprintf(os.Stderr, "sona: refusing connection from %s\n", args[1])
		return 1
	}
	path, err := browserSocketPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, "sona:", err)
		return 1
	}
	err = browser.RunHost(os.Stdin, os.Stdout, browser.HostConfig{
		Dial:       func() (net.Conn, error) { return net.Dial("unix", path) },
		Executable: browserExecutable(),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "sona:", err)
		return 1
	}
	return 0
}

// browserExecutable finds the executable of the browser that started this
// host. Browsers start hosts through cmd.exe, so the search skips shells
// between them.
func browserExecutable() string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(snap)
	type proc struct {
		parent uint32
		name   string
	}
	procs := map[uint32]proc{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		procs[e.ProcessID] = proc{e.ParentProcessID, strings.ToLower(windows.UTF16ToString(e.ExeFile[:]))}
	}
	pid := uint32(os.Getppid())
	for range 4 { // a short, bounded walk: PIDs can be reused
		p, ok := procs[pid]
		if !ok {
			return ""
		}
		if p.name != "cmd.exe" && p.name != "conhost.exe" {
			return processPath(pid)
		}
		pid = p.parent
	}
	return ""
}

func processPath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// hostManifest is the native messaging host manifest browsers read.
type hostManifest struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Path           string   `json:"path"`
	Type           string   `json:"type"`
	AllowedOrigins []string `json:"allowed_origins"`
}

func hostManifestPath() (string, error) {
	dir, err := sonaDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "browser-host.json"), nil
}

// registerBrowserHost lets browsers start exe as Sona's native messaging
// host, for Sona's extension only. It writes the host manifest and points
// each browser's registry key at it.
func registerBrowserHost(exe string) error {
	path, err := hostManifestPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(hostManifest{
		Name:           browser.HostName,
		Description:    "Connects the Sona browser extension to the Sona app",
		Path:           exe,
		Type:           "stdio",
		AllowedOrigins: []string{browser.AllowedOrigin},
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	for _, key := range browserHostKeys {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE)
		if err != nil {
			return fmt.Errorf("registering with browsers: %w", err)
		}
		err = k.SetStringValue("", path)
		k.Close()
		if err != nil {
			return fmt.Errorf("registering with browsers: %w", err)
		}
	}
	return nil
}

// unregisterBrowserHost removes what registerBrowserHost wrote.
func unregisterBrowserHost() error {
	var errs []error
	for _, key := range browserHostKeys {
		if err := registry.DeleteKey(registry.CURRENT_USER, key); err != nil && !errors.Is(err, registry.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if path, err := hostManifestPath(); err == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// browserHostRegistered reports whether browsers would start exe as the
// host: Chrome's key points at a manifest naming exe.
func browserHostRegistered(exe string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, browserHostKeys[0], registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	path, _, err := k.GetStringValue("")
	if err != nil {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var m hostManifest
	return json.Unmarshal(data, &m) == nil && strings.EqualFold(m.Path, exe)
}
