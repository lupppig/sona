package main

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// These tests drive the UI the way a user does: they lay out a snapshot,
// find controls through the semantic tree (what a screen reader sees) and
// click them with synthetic pointer or keyboard input, then check which
// action the UI asked for. They need no window or GPU.

type call struct {
	name, app string
	tab       int
	route     []string
	muted     bool
}

type fakeActions struct{ calls []call }

func (f *fakeActions) SetRoute(app string, devices []string) {
	f.calls = append(f.calls, call{name: "route", app: app, route: devices})
}
func (f *fakeActions) SetVolume(app string, v float32) {
	f.calls = append(f.calls, call{name: "volume", app: app})
}
func (f *fakeActions) SetMuted(app string, m bool) {
	f.calls = append(f.calls, call{name: "mute", app: app, muted: m})
}
func (f *fakeActions) SetTabRoute(browser, tab int, devices []string) {
	f.calls = append(f.calls, call{name: "tab-route", tab: tab, route: devices})
}
func (f *fakeActions) SetTabVolume(browser, tab int, v float32) {
	f.calls = append(f.calls, call{name: "tab-volume", tab: tab})
}
func (f *fakeActions) SetTabMuted(browser, tab int, m bool) {
	f.calls = append(f.calls, call{name: "tab-mute", tab: tab, muted: m})
}
func (f *fakeActions) SetBrowserIntegration(bool) { f.calls = append(f.calls, call{name: "browsers"}) }
func (f *fakeActions) SetTheme(string)            { f.calls = append(f.calls, call{name: "theme"}) }
func (f *fakeActions) SetStartWithWindows(bool)   { f.calls = append(f.calls, call{name: "startup"}) }
func (f *fakeActions) ResetRoutes()               { f.calls = append(f.calls, call{name: "reset"}) }
func (f *fakeActions) DismissNotice()             { f.calls = append(f.calls, call{name: "dismiss"}) }
func (f *fakeActions) OpenLogFolder()             { f.calls = append(f.calls, call{name: "logs"}) }

type harness struct {
	t      *testing.T
	ui     *ui
	act    *fakeActions
	router input.Router
	snap   snapshot
	now    time.Time
}

func newHarness(t *testing.T, s snapshot) *harness {
	act := &fakeActions{}
	h := &harness{t: t, ui: newUI(material.NewTheme(), act), act: act, snap: s, now: time.Unix(1e9, 0)}
	h.frame()
	return h
}

func (h *harness) frame() {
	h.now = h.now.Add(16 * time.Millisecond)
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Now:         h.now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1000, 680)),
		Source:      h.router.Source(),
	}
	h.ui.Layout(gtx, h.snap, false)
	h.router.Frame(gtx.Ops)
}

// find returns the bounds of the smallest clickable control whose label or
// description contains text.
func (h *harness) find(text string) image.Rectangle {
	h.t.Helper()
	var found []image.Rectangle
	var walk func(n input.SemanticNode, clickable *input.SemanticNode)
	walk = func(n input.SemanticNode, clickable *input.SemanticNode) {
		if n.Desc.Gestures&input.ClickGesture != 0 {
			clickable = &n
		}
		if clickable != nil && (strings.Contains(n.Desc.Label, text) || strings.Contains(n.Desc.Description, text)) {
			found = append(found, clickable.Desc.Bounds)
		}
		for _, c := range n.Children {
			walk(c, clickable)
		}
	}
	for _, n := range h.router.AppendSemantics(nil) {
		walk(n, nil)
	}
	if len(found) == 0 {
		h.t.Fatalf("no clickable control labelled %q", text)
	}
	// Scrolling areas also take clicks; the control is the smallest area
	// that matches.
	area := func(r image.Rectangle) int { return r.Dx() * r.Dy() }
	return slices.MinFunc(found, func(a, b image.Rectangle) int { return area(a) - area(b) })
}

func (h *harness) has(text string) bool {
	var walk func(n input.SemanticNode) bool
	walk = func(n input.SemanticNode) bool {
		if strings.Contains(n.Desc.Label, text) || strings.Contains(n.Desc.Description, text) {
			return true
		}
		return slices.ContainsFunc(n.Children, walk)
	}
	return slices.ContainsFunc(h.router.AppendSemantics(nil), walk)
}

func (h *harness) click(text string) {
	h.t.Helper()
	b := h.find(text)
	p := f32.Pt(float32(b.Min.X+b.Max.X)/2, float32(b.Min.Y+b.Max.Y)/2)
	h.router.Queue(
		pointer.Event{Kind: pointer.Press, Position: p, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Release, Position: p, Source: pointer.Mouse},
	)
	h.frame()
}

func (h *harness) lastCall() call {
	h.t.Helper()
	if len(h.act.calls) == 0 {
		h.t.Fatal("no action was requested")
	}
	return h.act.calls[len(h.act.calls)-1]
}

func testSnapshot() snapshot {
	return snapshot{
		Apps: []appView{{
			Key: `C:\Apps\Spotify.exe`, Name: "Spotify", Playing: true, Volume: 0.8,
			PlayingOn: []string{"Speakers"},
		}},
		Devices: []deviceView{
			{ID: "{spk}", Name: "Speakers", Format: "48 kHz · stereo", Default: true, Connected: true},
			{ID: "{hp}", Name: "Headphones", Format: "48 kHz · stereo", Connected: true},
		},
		Theme: themeSystem, StartupSupported: true, Default: "Speakers",
	}
}

func TestClickingDevicesBuildsRoute(t *testing.T) {
	h := newHarness(t, testSnapshot())
	h.click("Play Spotify on Headphones")
	if c := h.lastCall(); c.name != "route" || c.app != `C:\Apps\Spotify.exe` || !slices.Equal(c.route, []string{"{hp}"}) {
		t.Fatalf("patching Headphones requested %+v", c)
	}

	// The controller reports the route back; patching a second device
	// makes it a copy.
	h.snap.Apps[0].Route = []string{"{hp}"}
	h.frame()
	if !h.has("MAIN") {
		t.Error("the main device is not marked")
	}
	h.click("Play Spotify on Speakers")
	if c := h.lastCall(); !slices.Equal(c.route, []string{"{hp}", "{spk}"}) {
		t.Fatalf("patching Speakers requested %+v", c)
	}
	h.snap.Apps[0].Route = []string{"{hp}", "{spk}"}
	h.frame()
	if !h.has("COPY") {
		t.Error("the copy is not marked")
	}

	// Unpatching the main device promotes the copy; unpatching the last
	// returns the app to the Windows default.
	h.click("Stop playing Spotify on Headphones")
	if c := h.lastCall(); !slices.Equal(c.route, []string{"{spk}"}) {
		t.Fatalf("unpatching Headphones requested %+v", c)
	}
	h.snap.Apps[0].Route = []string{"{spk}"}
	h.frame()
	h.click("Stop playing Spotify on Speakers")
	if c := h.lastCall(); c.name != "route" || len(c.route) != 0 {
		t.Fatalf("unpatching the last device requested %+v", c)
	}
}

func TestMuteButton(t *testing.T) {
	h := newHarness(t, testSnapshot())
	h.click("Mute Spotify")
	if c := h.lastCall(); c.name != "mute" || !c.muted {
		t.Fatalf("mute button requested %+v", c)
	}
	h.snap.Apps[0].Muted = true
	h.frame()
	h.click("Unmute Spotify")
	if c := h.lastCall(); c.name != "mute" || c.muted {
		t.Fatalf("unmute button requested %+v", c)
	}
}

func TestNavigation(t *testing.T) {
	h := newHarness(t, testSnapshot())
	h.click("Outputs")
	if !h.has("48 kHz · stereo") {
		t.Error("Devices page does not show device formats")
	}
	h.click("Settings")
	h.click("Reset all routes")
	if c := h.lastCall(); c.name != "reset" {
		t.Fatalf("reset button requested %+v", c)
	}
	h.click("Dark")
	if c := h.lastCall(); c.name != "theme" {
		t.Fatalf("theme button requested %+v", c)
	}
}

// TestKeyboardReachesControls checks that the mute button can be reached
// with Tab and pressed with the keyboard.
func TestKeyboardReachesControls(t *testing.T) {
	h := newHarness(t, testSnapshot())
	for i := 0; i < 20; i++ {
		h.router.MoveFocus(key.FocusForward)
		h.frame()
		h.router.ClickFocus()
		h.frame()
		for _, c := range h.act.calls {
			if c.name == "mute" {
				return
			}
		}
		if h.ui.page != pageApps {
			// Focus passed over a navigation button; go back to the apps.
			h.ui.page = pageApps
			h.frame()
		}
	}
	t.Fatalf("mute button not reachable by keyboard; actions: %+v", h.act.calls)
}

func TestEmptyStateAndNotice(t *testing.T) {
	s := testSnapshot()
	s.Apps = nil
	s.Notice = "Couldn't change the volume"
	h := newHarness(t, s)
	if !h.has("No apps are playing audio") {
		t.Error("empty state missing")
	}
	h.click("Dismiss")
	if c := h.lastCall(); c.name != "dismiss" {
		t.Fatalf("dismiss requested %+v", c)
	}
}

func TestBrowserTabs(t *testing.T) {
	s := testSnapshot()
	s.Apps = []appView{{
		Key: `C:\Brave\brave.exe`, Name: "Brave", Detached: true,
		Browser: &browserView{ID: 1, OtherAudible: 2, Tabs: []tabView{
			{ID: 7, Title: "Lofi radio", Site: "youtube.com", Volume: 1, Devices: []string{"Speakers"}},
		}},
	}}
	h := newHarness(t, s)
	if !h.has("Lofi radio") || !h.has("2 other tabs are playing") {
		t.Fatal("routed tab or the count of other tabs is missing")
	}
	if h.has("Mute Brave") {
		t.Error("a browser known only through its extension shows app controls")
	}
	h.click("Play tab Lofi radio on Headphones")
	if c := h.lastCall(); c.name != "tab-route" || c.tab != 7 || !slices.Equal(c.route, []string{"Speakers", "Headphones"}) {
		t.Fatalf("adding Headphones requested %+v", c)
	}
	h.click("Stop playing tab Lofi radio on Speakers")
	if c := h.lastCall(); c.name != "tab-route" || len(c.route) != 0 {
		t.Fatalf("unpatching the tab's only device requested %+v", c)
	}
	h.click("Mute tab Lofi radio")
	if c := h.lastCall(); c.name != "tab-mute" || !c.muted || c.tab != 7 {
		t.Fatalf("mute requested %+v", c)
	}
}

func TestBrowserIntegrationSwitch(t *testing.T) {
	s := testSnapshot()
	s.BrowserSupported = true
	h := newHarness(t, s)
	h.click("Settings")
	h.click("Connect the browser extension")
	if c := h.lastCall(); c.name != "browsers" {
		t.Fatalf("switch requested %+v", c)
	}
}

func TestShortDeviceName(t *testing.T) {
	for in, want := range map[string]string{
		"Speakers (Logi USB Headset)":           "Logi USB Headset",
		"Speakers / Headphones (Realtek Audio)": "Realtek Audio",
		"Headphones":                            "Headphones",
		"Odd ()":                                "Odd ()",
	} {
		if got := shortDeviceName(in); got != want {
			t.Errorf("shortDeviceName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAppSummary(t *testing.T) {
	s := testSnapshot()
	for _, c := range []struct {
		a    appView
		want string
	}{
		{appView{Playing: true, PlayingOn: []string{"Speakers"}}, "Windows default · Speakers"},
		{appView{}, "Idle"},
		{appView{Playing: true, Route: []string{"{hp}"}}, "→ Headphones"},
		{appView{Playing: true, Route: []string{"{hp}", "{spk}"}}, "→ Headphones +1 copy"},
		{appView{Route: []string{"{hp}"}}, "→ Headphones · idle"},
		{appView{Playing: true, Muted: true, Route: []string{"{hp}"}}, "Muted"},
	} {
		if got := appSummary(s, c.a); got != c.want {
			t.Errorf("appSummary(%+v) = %q, want %q", c.a, got, c.want)
		}
	}
}

func TestPageByName(t *testing.T) {
	for name, want := range map[string]page{"apps": pageApps, "Outputs": pageOutputs, "devices": pageOutputs, "SETTINGS": pageSettings} {
		if got, ok := pageByName(name); !ok || got != want {
			t.Errorf("pageByName(%q) = %v, %v", name, got, ok)
		}
	}
	if _, ok := pageByName("mixer"); ok {
		t.Error("unknown page accepted")
	}
}

// TestSettingsDiagnostics checks the diagnostics buttons and the report:
// it names outputs, apps and copies, but not tab titles.
func TestSettingsDiagnostics(t *testing.T) {
	s := testSnapshot()
	s.Version = "v0.1.0"
	s.Apps = append(s.Apps, appView{Key: `C:\b\brave.exe`, Name: "Brave", Browser: &browserView{ID: 1, Tabs: []tabView{{ID: 1, Title: "Private title"}}}})
	s.Streams = []streamView{{Name: "chrome.exe", Routes: []routeView{{Device: "{hp}", Connected: true, Buffered: 480, DriftPPM: 12}}}}
	h := newHarness(t, s)
	h.click("Settings")
	// The diagnostics are at the end of the page.
	h.ui.list.Position = layout.Position{First: 100}
	h.frame()
	h.click("Open log folder")
	if c := h.lastCall(); c.name != "logs" {
		t.Fatalf("Open log folder requested %+v", c)
	}
	report := diagnosticsText(s)
	for _, want := range []string{"Sona v0.1.0", "Speakers: connected", "Spotify:", "chrome.exe → Headphones", "1 tab routed"} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "Private title") {
		t.Error("report includes a tab's title")
	}
}

func TestBrowserStatus(t *testing.T) {
	s := testSnapshot()
	s.BrowserSupported, s.BrowserIntegration = true, true
	h := newHarness(t, s)
	h.click("Settings")
	if !h.has("WAITING FOR A BROWSER") {
		t.Error("no waiting status without a connected browser")
	}
	h.snap.Apps = append(h.snap.Apps, appView{Key: `C:\b\brave.exe`, Name: "Brave", Browser: &browserView{ID: 1}})
	h.frame()
	if !h.has("CONNECTED") || !h.has("BRAVE · 0 TABS ROUTED") {
		t.Error("connected browser not shown")
	}
}

// TestTabLevels checks tabs get a meter only when their browser reports
// levels.
func TestTabLevels(t *testing.T) {
	s := testSnapshot()
	s.Apps = []appView{{
		Key: `C:\Brave\brave.exe`, Name: "Brave",
		Browser: &browserView{ID: 1, Tabs: []tabView{{ID: 7, Title: "Lofi radio", Volume: 1}}},
	}}
	h := newHarness(t, s)
	if got := h.ui.tabLevel(tabKey(1, 7)); got != -1 {
		t.Errorf("tab level without reports = %g, want -1 (no meter)", got)
	}
	h.snap.Levels.Tabs = map[string]float32{tabKey(1, 7): 1}
	h.frame()
	if got := h.ui.tabLevel(tabKey(1, 7)); got != 1 {
		t.Errorf("tab level at full scale = %g, want 1", got)
	}
}

// TestGridScrollsSideways checks that device columns that don't fit the
// window can be scrolled to, with Shift+wheel, and used.
func TestGridScrollsSideways(t *testing.T) {
	s := testSnapshot()
	for i := range 8 {
		id := fmt.Sprintf("{d%d}", i)
		s.Devices = append(s.Devices, deviceView{ID: id, Name: fmt.Sprintf("Output %d", i), Connected: true})
	}
	h := newHarness(t, s)
	const last = "Play Spotify on Output 7"
	if b := h.find(last); b.Min.X < 1000 {
		t.Fatalf("the last column is at %v, inside the window, before scrolling", b)
	}
	b := h.find("Play Spotify on Speakers")
	h.router.Queue(pointer.Event{
		Kind: pointer.Scroll, Source: pointer.Mouse, Modifiers: key.ModShift,
		Position: f32.Pt(float32(b.Min.X), float32(b.Min.Y)), Scroll: f32.Pt(5000, 0),
	})
	h.frame()
	h.frame()
	if b := h.find(last); b.Max.X > 1000 {
		t.Fatalf("the last column is at %v after scrolling to the end", b)
	}
	h.click(last)
	if c := h.lastCall(); c.name != "route" || !slices.Equal(c.route, []string{"{d7}"}) {
		t.Fatalf("patching the last column requested %+v", c)
	}
}
