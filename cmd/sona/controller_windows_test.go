//go:build windows && (amd64 || arm64)

package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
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
	c, err := newController(defaultConfig(), path, "", log)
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
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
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
