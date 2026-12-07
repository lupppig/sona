//go:build windows && (amd64 || arm64)

// Command sona is the Sona desktop application: it shows the applications
// playing audio and the output devices, and routes each application to the
// devices the user picks, with its volume and mute.
//
// It is built on the public packages only: sona for the engine and
// platform/wasapi for Windows devices, capture and application routing.
package main

import (
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"gioui.org/app"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// maxLogSize is the size above which the log is started afresh.
const maxLogSize = 1 << 20

func main() {
	// A browser starting Sona to connect its extension passes arguments
	// the flag package would reject, so this comes first.
	if isBrowserHostLaunch(os.Args) {
		os.Exit(runBrowserHost(os.Args))
	}
	cfgDir, _ := os.UserConfigDir()
	cfgPath := flag.String("config", filepath.Join(cfgDir, "Sona", "config.json"), "settings `file`")
	background := flag.Bool("background", false, "start minimized, as when started at sign-in")
	startPage := flag.String("page", "apps", "page to open: apps, devices or settings")
	unregisterFlag := flag.Bool("unregister", false, "remove Sona's start at sign-in and browser registrations, then exit (the installer runs this on uninstall)")
	flag.Parse()

	if *unregisterFlag {
		if err := unregister(); err != nil {
			fmt.Fprintln(os.Stderr, "sona:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	if !acquireSingleInstance() {
		showError("Sona is already running.")
		os.Exit(1)
	}
	log, logPath := openLog()
	cfg, cfgErr := loadConfig(*cfgPath)
	if cfgErr != nil {
		// Keep the damaged file for the user to inspect or fix, and save
		// this session's settings beside it.
		log.Error("settings unreadable", "err", cfgErr)
		*cfgPath += ".new"
	}
	socket, err := browserSocketPath()
	if err != nil {
		log.Warn("browser extensions can't connect", "err", err)
	}
	ctl, err := newController(cfg, *cfgPath, logPath, socket, log)
	if err != nil {
		log.Error("startup failed", "err", err)
		showError("Sona couldn't start: " + err.Error())
		os.Exit(1)
	}
	if cfgErr != nil {
		ctl.fail("Your settings couldn't be read, so Sona started with defaults", cfgErr)
	}

	go func() {
		err := run(ctl, *background, *startPage)
		ctl.Close()
		if err != nil {
			log.Error("window failed", "err", err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run(ctl *controller, background bool, startPage string) error {
	w := new(app.Window)
	opts := []app.Option{app.Title("Sona"), app.Size(unit.Dp(1000), unit.Dp(680)), app.MinSize(unit.Dp(760), unit.Dp(480))}
	if background {
		opts = append(opts, app.Minimized.Option())
	}
	w.Option(opts...)
	ctl.invalidate = w.Invalidate

	u := newUI(material.NewTheme(), ctl)
	for i, name := range pageNames {
		if name == capitalize(startPage) {
			u.page = page(i)
		}
	}
	var (
		ops      op.Ops
		hwnd     uintptr
		lastDark = -1
	)
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.Win32ViewEvent:
			hwnd, lastDark = e.HWND, -1
		case app.FrameEvent:
			dark := isDark(ctl.Theme())
			if d := btoi(dark); hwnd != 0 && d != lastDark {
				setDarkTitleBar(hwnd, dark)
				lastDark = d
			}
			gtx := app.NewContext(&ops, e)
			u.Layout(gtx, ctl.Snapshot(), dark)
			e.Frame(gtx.Ops)
		}
	}
}

func isDark(theme string) bool {
	switch theme {
	case themeDark:
		return true
	case themeLight:
		return false
	default:
		return systemDark()
	}
}

// openLog opens the log in the user's local app data, keeping it under
// maxLogSize. If that fails, logging is discarded rather than stopping
// the app.
func openLog() (*slog.Logger, string) {
	dir, err := os.UserCacheDir() // %LOCALAPPDATA% on Windows
	if err != nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil)), ""
	}
	path := filepath.Join(dir, "Sona", "sona.log")
	os.MkdirAll(filepath.Dir(path), 0o755)
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxLogSize {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil)), ""
	}
	log := slog.New(slog.NewTextHandler(f, nil))
	log.Info("Sona started", "version", version, "pid", os.Getpid())
	return log, path
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return fmt.Sprintf("%c%s", s[0]&^0x20, s[1:])
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
