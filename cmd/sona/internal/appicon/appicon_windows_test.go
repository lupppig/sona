//go:build windows && (amd64 || arm64)

package appicon

import (
	"image"
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	windir := os.Getenv("WINDIR")
	if windir == "" {
		windir = `C:\Windows`
	}
	for _, size := range []int{16, 32, 48} {
		for _, exe := range []string{"explorer.exe", "notepad.exe"} {
			path := filepath.Join(windir, exe)
			img, err := Load(path, size)
			if err != nil {
				t.Errorf("Load(%s, %d): %v", exe, size, err)
				continue
			}
			if got := img.Bounds(); got != image.Rect(0, 0, size, size) {
				t.Errorf("%s at %d: bounds %v", exe, size, got)
			}
			opaque, clear := 0, 0
			for y := 0; y < size; y++ {
				for x := 0; x < size; x++ {
					switch _, _, _, a := img.At(x, y).RGBA(); a {
					case 0xffff:
						opaque++
					case 0:
						clear++
					}
				}
			}
			t.Logf("%s at %d px: %d opaque, %d transparent of %d pixels", exe, size, opaque, clear, size*size)
			// A real icon has a shape: some pixels drawn, some not.
			if opaque == 0 || clear == 0 {
				t.Errorf("%s at %d: %d opaque and %d transparent pixels, want both", exe, size, opaque, clear)
			}
		}
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "missing.exe"), 32); err == nil {
		t.Error("Load of a missing file succeeded")
	}
	// A text file has no icon resources.
	txt := filepath.Join(t.TempDir(), "plain.exe")
	if err := os.WriteFile(txt, []byte("not an executable"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(txt, 32); err == nil {
		t.Error("Load of a file without icons succeeded")
	}
	if _, err := Load(`C:\Windows\explorer.exe`, 0); err == nil {
		t.Error("Load with size 0 succeeded")
	}
}
