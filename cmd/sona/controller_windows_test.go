//go:build windows && (amd64 || arm64)

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestControllerPersistsRoutes drives the controller's actions and checks
// what reaches the config file. It routes an executable that isn't
// running, so nothing changes in Windows: the route stays pending.
func TestControllerPersistsRoutes(t *testing.T) {
	if os.Getenv("SONA_HW_TEST") == "" {
		t.Skip("set SONA_HW_TEST=1: the controller opens the machine's audio devices")
	}
	path := filepath.Join(t.TempDir(), "config.json")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c, err := newController(defaultConfig(), path, "", "", log)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	devices := c.Snapshot().Devices
	if len(devices) == 0 {
		t.Skip("no output devices")
	}
	const app = `C:\Sona\test\not-running.exe`
	id := devices[0].ID

	waitFor := func(what string, ok func(config) bool) {
		t.Helper()
		// A ceiling, not a target: the first run of a new test binary
		// can take seconds to start, while Windows scans it.
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if cfg, err := loadConfig(path); err == nil && ok(cfg) {
				return
			}
		}
		cfg, _ := loadConfig(path)
		t.Fatalf("%s: config is %+v", what, cfg)
	}

	c.SetRoute(app, []string{id})
	waitFor("route saved", func(cfg config) bool {
		for exe, r := range cfg.Routes {
			if exe == "c:\\sona\\test\\not-running.exe" && slices.Equal(r, []string{id}) {
				return true
			}
		}
		return false
	})
	if cfg, _ := loadConfig(path); cfg.DeviceNames[id] != devices[0].Name {
		t.Errorf("device name not remembered: %+v", cfg.DeviceNames)
	}

	c.SetTheme(themeDark)
	waitFor("theme saved", func(cfg config) bool { return cfg.Theme == themeDark })

	c.ResetRoutes()
	waitFor("routes reset", func(cfg config) bool { return len(cfg.Routes) == 0 })
	if n := len(c.router.Routes()); n != 0 {
		t.Errorf("router still manages %d routes after reset", n)
	}
}

// TestControllerShowsBrowserTabs connects a fake browser host to the
// controller's socket and checks that its routed tab appears on a card for
// the browser, and that tab actions reach the host.
func TestControllerShowsBrowserTabs(t *testing.T) {
	if os.Getenv("SONA_HW_TEST") == "" {
		t.Skip("set SONA_HW_TEST=1: the controller opens the machine's audio devices")
	}
	dir, err := os.MkdirTemp("", "sona") // short: socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "b.sock")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c, err := newController(defaultConfig(), filepath.Join(t.TempDir(), "config.json"), "", sock, log)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	devices := c.Snapshot().Devices
	if len(devices) == 0 {
		t.Skip("no output devices")
	}

	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	lines := bufio.NewReader(conn)
	readLine := func() string {
		t.Helper()
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		l, err := lines.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(l)
	}
	if l := readLine(); l != `{"type":"hello"}` {
		t.Fatalf("greeting %s", l)
	}
	const exe = `C:\Sona\test\browser.exe`
	state, _ := json.Marshal(map[string]any{
		"type": "state", "version": 1, "browser": "TestBrowser", "otherAudible": 1,
		"tabs": []map[string]any{{"tabId": 7, "title": "Song", "site": "example.com", "volume": 1, "devices": []string{devices[0].Name}}},
	})
	fmt.Fprintf(conn, "{\"type\":\"host\",\"executable\":%q}\n%s\n", exe, state)

	var bv *browserView
	for deadline := time.Now().Add(5 * time.Second); bv == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("browser card missing; apps %+v", c.Snapshot().Apps)
		}
		for _, a := range c.Snapshot().Apps {
			if a.Key == exe && a.Detached && a.Browser != nil && len(a.Browser.Tabs) == 1 {
				bv = a.Browser
			}
		}
	}
	if tab := bv.Tabs[0]; tab.Title != "Song" || !slices.Equal(tab.Devices, []string{devices[0].Name}) || bv.OtherAudible != 1 {
		t.Errorf("browser view %+v", bv)
	}

	c.SetTabRoute(bv.ID, 7, []string{devices[0].Name, "Elsewhere"})
	want, _ := json.Marshal(map[string]any{"devices": []string{devices[0].Name, "Elsewhere"}, "tabId": 7, "type": "route"})
	if l := readLine(); l != string(want) {
		t.Errorf("route command %s, want %s", l, want)
	}
	c.SetTabVolume(bv.ID, 7, 0.5)
	if l := readLine(); l != `{"tabId":7,"type":"volume","volume":0.5}` {
		t.Errorf("volume command %s", l)
	}
}
