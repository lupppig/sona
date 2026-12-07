package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.json")
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, defaultConfig()) {
		t.Fatalf("missing file gave %+v, want defaults", cfg)
	}
	cfg.Theme = themeDark
	cfg.Routes[`C:\Apps\Spotify.exe`] = []string{"{a}", "{b}"}
	cfg.DeviceNames["{a}"] = "Headphones"
	if err := cfg.save(path); err != nil {
		t.Fatal(err)
	}
	got, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("loaded %+v, saved %+v", got, cfg)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("save left %d files in the directory, want only the config", len(entries))
	}
}

func TestConfigRejectsDamagedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"routes": [`), 0o644)
	if _, err := loadConfig(path); err == nil {
		t.Fatal("damaged config loaded without error")
	}
}

func TestConfigUnknownThemeFallsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"theme": "neon"}`), 0o644)
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != themeSystem || cfg.Routes == nil || cfg.DeviceNames == nil {
		t.Fatalf("got %+v", cfg)
	}
}
