//go:build windows && (amd64 || arm64)

package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/lupppig/sona/cmd/sona/internal/appicon"
)

// TestRenderPages renders every page in both themes offscreen with the
// GPU renderer the app uses, and writes PNGs to $SONA_UI_SNAPSHOTS for
// review. It is skipped unless that variable is set.
func TestRenderPages(t *testing.T) {
	dir := os.Getenv("SONA_UI_SNAPSHOTS")
	if dir == "" {
		t.Skip("set SONA_UI_SNAPSHOTS to a directory to render the UI")
	}
	s := testSnapshot()
	s.Apps = append(s.Apps, appView{
		Key: `C:\Apps\brave.exe`, Name: "Brave", Playing: true, Volume: 1, PlayingOn: []string{"Speakers"},
		Browser: &browserView{ID: 1, OtherAudible: 2, Tabs: []tabView{
			{ID: 7, Title: "Lofi hip hop radio - beats to relax to", Site: "youtube.com", Volume: 0.7, Devices: []string{"Headphones"}},
			{ID: 9, Title: "Podcast episode 42", Site: "open.spotify.com", Volume: 1, Muted: true,
				Devices: []string{"Speakers", "Bluetooth Earbuds"}, Err: "Not connected: Bluetooth Earbuds"},
		}},
	}, appView{
		Key: `C:\Apps\chrome.exe`, Name: "Google Chrome", Playing: true, Volume: 0.45,
		Route: []string{"{hp}", "{spk}"}, PlayingOn: []string{"Headphones"},
	}, appView{
		Key: `C:\Apps\game.exe`, Name: "Game", Volume: 1, Muted: true,
		Route: []string{"{bt}"}, Err: "Couldn't apply this route: device not found",
	})
	s.Devices = append(s.Devices, deviceView{ID: "{bt}", Name: "Bluetooth Earbuds"})
	s.Devices[1].Copies = 1
	s.Streams = []streamView{{Name: "chrome.exe", Routes: []routeView{{Device: "{spk}", Connected: true, Buffered: 1440, DriftPPM: 41}}}}
	s.BrowserSupported, s.BrowserIntegration = true, true
	s.LogPath, s.ConfigPath = `C:\Users\you\AppData\Local\Sona\sona.log`, `C:\Users\you\AppData\Roaming\Sona\config.json`

	// Levels and an icon, as the controller provides them.
	s.Levels = levels{
		Apps:    map[string]float32{`C:\Apps\Spotify.exe`: 0.5, `C:\Apps\chrome.exe`: 0.95},
		Devices: map[string]float32{"{spk}": 0.6, "{hp}": 0.2},
		Tabs:    map[string]float32{tabKey(1, 7): 0.4},
	}
	if icon, err := appicon.Load(`C:\Windows\notepad.exe`, iconSize); err == nil {
		s.Apps[0].Icon = icon
	}

	const w, h = 1180, 740
	win, err := headless.NewWindow(w, h)
	if err != nil {
		t.Fatal(err)
	}
	defer win.Release()
	for _, dark := range []bool{false, true} {
		for p := range pageNames {
			u := newUI(material.NewTheme(), &fakeActions{})
			u.page = page(p)
			ops := new(op.Ops)
			gtx := layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(w, h))}
			u.Layout(gtx, s, dark)
			if err := win.Frame(ops); err != nil {
				t.Fatal(err)
			}
			img := image.NewRGBA(image.Rect(0, 0, w, h))
			if err := win.Screenshot(img); err != nil {
				t.Fatal(err)
			}
			name := pageNames[p]
			if dark {
				name += "-dark"
			}
			f, err := os.Create(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			png.Encode(f, img)
			f.Close()
		}
	}

	// At the window's minimum width, the grid scrolls sideways.
	const nw, nh = 900, 520
	narrow, err := headless.NewWindow(nw, nh)
	if err != nil {
		t.Fatal(err)
	}
	defer narrow.Release()
	s.Devices = append(s.Devices, deviceView{ID: "{hdmi}", Name: "LG TV (NVIDIA High Definition Audio)"})
	u := newUI(material.NewTheme(), &fakeActions{})
	ops := new(op.Ops)
	gtx := layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(nw, nh))}
	u.Layout(gtx, s, true)
	if err := narrow.Frame(ops); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, nw, nh))
	if err := narrow.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "apps-narrow-dark.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
