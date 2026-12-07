package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Theme choices.
const (
	themeSystem = "system"
	themeLight  = "light"
	themeDark   = "dark"
)

// config is what Sona remembers between runs. Routes are kept here, not
// only in Windows, because a route's copies to extra devices exist only
// while Sona runs and are restored from this file.
type config struct {
	Theme string `json:"theme"`
	// Routes maps an executable path to the device IDs it plays on, the
	// first moving the application and the rest playing copies.
	Routes map[string][]string `json:"routes,omitempty"`
	// DeviceNames remembers device names, so routes to a device that is
	// unplugged can still be shown by name.
	DeviceNames map[string]string `json:"deviceNames,omitempty"`
	// BrowserIntegration lets browsers start Sona to connect its
	// extension. It is registered again at startup in case Sona moved.
	BrowserIntegration bool `json:"browserIntegration,omitempty"`
}

func defaultConfig() config {
	return config{Theme: themeSystem, Routes: map[string][]string{}, DeviceNames: map[string]string{}}
}

// loadConfig reads path. A missing file gives the defaults; a damaged one
// is an error, so the user's routes are not silently overwritten.
func loadConfig(path string) (config, error) {
	cfg := defaultConfig()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return defaultConfig(), fmt.Errorf("reading %s: %w", path, err)
	}
	switch cfg.Theme {
	case themeSystem, themeLight, themeDark:
	default:
		cfg.Theme = themeSystem
	}
	if cfg.Routes == nil {
		cfg.Routes = map[string][]string{}
	}
	if cfg.DeviceNames == nil {
		cfg.DeviceNames = map[string]string{}
	}
	return cfg, nil
}

// save writes the config atomically: a crash mid-write leaves the
// previous file intact.
func (c config) save(path string) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
