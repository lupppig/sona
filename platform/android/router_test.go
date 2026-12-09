package android

import (
	"bufio"
	"encoding/json"
	"errors"
	"math"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lupppig/sona"
)

// fakeHelper answers the helper's protocol from canned state, as the
// helper in android/sona does on a phone.
type fakeHelper struct {
	t      *testing.T
	ln     net.Listener
	refuse atomic.Bool // close connections, as the helper does to apps it doesn't serve

	mu       sync.Mutex
	outputs  []map[string]any
	apps     []map[string]any
	players  []map[string]any
	applied  []map[string]any // apply requests, in order
	watchers []net.Conn
}

// testTransport reaches a fakeHelper; with none, the helper isn't running.
type testTransport struct{ port atomic.Int64 }

func (t *testTransport) dial() (net.Conn, error) {
	return dialPort(portOrEmpty(int(t.port.Load())))
}

func portOrEmpty(port int) string {
	if port == 0 {
		return ""
	}
	return strconv.Itoa(port)
}

func startFakeHelper(t *testing.T, r *Router) *fakeHelper {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := &fakeHelper{
		t: t, ln: ln,
		outputs: []map[string]any{
			{"type": 2, "address": "", "name": "Speaker", "id": 3},
			{"type": 8, "address": "92:76:4E:52:FF:C7", "name": "HECATE G2000", "id": 119},
		},
		apps: []map[string]any{
			{"package": "com.spotify.music", "label": "Spotify", "uid": 10220, "likely": true},
			{"package": "com.google.android.youtube", "label": "YouTube", "uid": 10180, "likely": true},
			{"package": "com.android.chrome", "label": "Chrome", "uid": 10150, "likely": false},
			{"package": "com.example.notes", "label": "Notes", "uid": 10300, "likely": false},
			{"package": "com.sona.app", "label": "Sona", "uid": 10400, "likely": true},
		},
	}
	t.Cleanup(h.stop)
	go h.serve()
	r.t.(*testTransport).port.Store(int64(ln.Addr().(*net.TCPAddr).Port))
	return h
}

func (h *fakeHelper) serve() {
	for {
		c, err := h.ln.Accept()
		if err != nil {
			return
		}
		go h.handle(c)
	}
}

func (h *fakeHelper) handle(c net.Conn) {
	r := bufio.NewReader(c)
	if h.refuse.Load() {
		c.Close()
		return
	}
	line, err := r.ReadBytes('\n')
	if err != nil {
		c.Close()
		return
	}
	var req map[string]any
	if err := json.Unmarshal(line, &req); err != nil {
		h.t.Errorf("bad request %q: %v", line, err)
		c.Close()
		return
	}
	reply := map[string]any{"ok": true}
	h.mu.Lock()
	switch {
	case req["protocol"] != float64(ProtocolVersion):
		reply = map[string]any{"error": "wrong protocol"}
	case req["cmd"] == "watch":
		h.watchers = append(h.watchers, c)
		h.mu.Unlock()
		return // kept open; events are written by changed
	case req["cmd"] == "hello":
		reply["uid"] = 2000
	case req["cmd"] == "outputs":
		reply["outputs"] = h.outputs
	case req["cmd"] == "apps":
		reply["apps"] = h.apps
	case req["cmd"] == "players":
		reply["players"] = h.players
	case req["cmd"] == "apply":
		h.applied = append(h.applied, req)
	default:
		reply = map[string]any{"error": "unknown command"}
	}
	h.mu.Unlock()
	json.NewEncoder(c).Encode(reply)
	c.Close()
}

// changed reports a change to the watchers.
func (h *fakeHelper) changed() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.watchers {
		c.Write([]byte(`{"event":"changed"}` + "\n"))
	}
}

func (h *fakeHelper) stop() {
	h.ln.Close()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.watchers {
		c.Close()
	}
	h.watchers = nil
}

func (h *fakeHelper) lastApply(t *testing.T) map[string]any {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.applied) == 0 {
		t.Fatal("the helper got no settings")
	}
	return h.applied[len(h.applied)-1]
}

func newRouter(t *testing.T, dir string) *Router {
	t.Helper()
	r, err := NewRouter(Options{Dir: dir, Package: "com.sona.app"})
	if err != nil {
		t.Fatal(err)
	}
	r.t = &testTransport{}
	t.Cleanup(func() { r.Close() })
	return r
}

var hecate = DeviceID(8, "92:76:4E:52:FF:C7")

func TestDevicesAreKeptByTypeAndAddress(t *testing.T) {
	r := newRouter(t, t.TempDir())
	startFakeHelper(t, r)
	devices, err := r.Devices()
	if err != nil {
		t.Fatal(err)
	}
	want := []sona.OutputDevice{
		{ID: "2:", Name: "Speaker"},
		{ID: "8:92:76:4E:52:FF:C7", Name: "HECATE G2000"},
	}
	if !reflect.DeepEqual(devices, want) {
		t.Errorf("devices %+v, want %+v", devices, want)
	}
}

func TestAppsListsPlayingThenLikely(t *testing.T) {
	r := newRouter(t, t.TempDir())
	h := startFakeHelper(t, r)
	h.players = []map[string]any{
		{"uid": 10150, "state": 2, "deviceId": 119}, // Chrome, playing
		{"uid": 10220, "state": 3, "deviceId": 3},   // Spotify, paused
		{"uid": 10400, "state": 2, "deviceId": 3},   // this app
		{"uid": 1000, "state": 2, "deviceId": 3},    // the system
	}
	if err := r.SetVolume("com.example.notes", 0.5); err != nil {
		t.Fatal(err)
	}
	apps, err := r.Apps()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range apps {
		got = append(got, a.ID)
	}
	// Chrome plays, so it comes first though it isn't likely to; Notes
	// has settings; Sona is the app itself.
	want := []string{"com.android.chrome", "com.example.notes", "com.spotify.music", "com.google.android.youtube"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("apps %v, want %v", got, want)
	}
	if a := apps[0]; !a.Playing || !reflect.DeepEqual(a.PlayingOn, []sona.DeviceID{hecate}) || a.Name != "Chrome" {
		t.Errorf("Chrome: %+v", a)
	}
	if a := apps[1]; a.Playing || a.Volume != 0.5 {
		t.Errorf("Notes: %+v", a)
	}

	// Chrome was seen playing, so it is listed after it stops.
	h.players = nil
	apps, err = r.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 4 || apps[0].ID != "com.android.chrome" || apps[0].Playing {
		t.Errorf("after Chrome stopped: %+v", apps)
	}
}

func TestSettingsReachTheHelper(t *testing.T) {
	r := newRouter(t, t.TempDir())
	h := startFakeHelper(t, r)
	must(t, r.SetRoute("com.spotify.music", hecate))
	must(t, r.SetVolume("com.spotify.music", 0.5))
	must(t, r.SetMuted("com.google.android.youtube", true))
	must(t, r.SetVolume("com.uninstalled.app", 0.3))
	must(t, r.SetPlayTogether(true))

	golden, err := os.ReadFile(filepath.Join("testdata", "apply.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	must(t, json.Unmarshal(golden, &want))
	if got := h.lastApply(t); !reflect.DeepEqual(got, want) {
		b, _ := json.Marshal(got)
		t.Errorf("the helper got\n%s\nwant (testdata/apply.json, which the helper's own test reads too)\n%s", b, golden)
	}
}

func TestSettingsWaitForTheHelper(t *testing.T) {
	dir := t.TempDir()
	r := newRouter(t, dir)
	// No helper: saved, no error.
	must(t, r.SetRoute("com.spotify.music", hecate))
	if r.HelperRunning() {
		t.Fatal("HelperRunning without a helper")
	}
	if _, err := r.Apps(); !errors.Is(err, ErrHelperNotRunning) {
		t.Fatalf("Apps without a helper: %v, want ErrHelperNotRunning", err)
	}

	// A new Router, as after the app restarts, reads them back, and
	// sends them when the helper starts.
	r2 := newRouter(t, dir)
	changes, stop := r2.Subscribe()
	defer stop()
	h := startFakeHelper(t, r2)
	wait(t, changes, "the helper starting")
	if !r2.HelperRunning() {
		t.Fatal("helper not running")
	}
	apps := h.lastApply(t)["apps"].([]any)
	if len(apps) != 1 || apps[0].(map[string]any)["uid"] != float64(10220) {
		t.Errorf("sent %v", apps)
	}
}

func TestDefaultsAreForgotten(t *testing.T) {
	dir := t.TempDir()
	r := newRouter(t, dir)
	must(t, r.SetRoute("com.spotify.music", hecate))
	must(t, r.SetMuted("com.spotify.music", true))
	must(t, r.SetRoute("com.spotify.music"))
	must(t, r.SetMuted("com.spotify.music", false))
	b, err := os.ReadFile(filepath.Join(dir, settingsFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "spotify") {
		t.Errorf("settings still name Spotify:\n%s", b)
	}

	must(t, r.SetVolume("com.spotify.music", 0.2))
	must(t, r.Reset("com.spotify.music"))
	if s := r.settings.app("com.spotify.music"); s != defaultApp {
		t.Errorf("after Reset: %+v", s)
	}
}

func TestInvalidSettingsAreRefused(t *testing.T) {
	r := newRouter(t, t.TempDir())
	if err := r.SetRoute("a", hecate, "2:"); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("two devices: %v, want ErrUnsupported", err)
	}
	if err := r.SetRoute("a", "speaker"); !errors.Is(err, sona.ErrUnknownDevice) {
		t.Errorf("a device ID that isn't Android's: %v, want ErrUnknownDevice", err)
	}
	for _, v := range []float32{-0.1, 1.1, float32(math.NaN())} {
		if err := r.SetVolume("a", v); !errors.Is(err, sona.ErrInvalidConfig) {
			t.Errorf("volume %v: %v, want ErrInvalidConfig", v, err)
		}
	}
	if _, err := NewRouter(Options{}); !errors.Is(err, sona.ErrInvalidConfig) {
		t.Errorf("no Dir: %v", err)
	}
}

func TestAHelperRefusingTheAppIsNotRunning(t *testing.T) {
	r := newRouter(t, t.TempDir())
	h := startFakeHelper(t, r)
	h.refuse.Store(true) // as a helper started for another app would
	if r.HelperRunning() {
		t.Error("a helper refusing the app counts as running")
	}
	if _, err := r.Devices(); !errors.Is(err, ErrHelperNotRunning) {
		t.Errorf("Devices: %v, want ErrHelperNotRunning", err)
	}
}

// TestThroughADB drives a fake helper through a fake adb, which answers
// getprop with the helper's port and forwards a port to itself, as
// adb forward does on a computer.
func TestThroughADB(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake adb is a shell script")
	}
	scratch := newRouter(t, t.TempDir())
	h := startFakeHelper(t, scratch)
	port := h.ln.Addr().(*net.TCPAddr).Port
	dir := t.TempDir()
	log := filepath.Join(dir, "adb.log")
	adb := filepath.Join(dir, "adb")
	script := `#!/bin/sh
echo "$@" >> '` + log + `'
[ "$1" = -s ] && shift 2
case "$1 $2" in
"shell getprop") echo ` + strconv.Itoa(port) + ` ;;
"forward tcp:0") echo "$3" | cut -d: -f2 ;;
"shell CLASSPATH"*) ;;
*) echo "unexpected: $*" >&2; exit 1 ;;
esac
`
	must(t, os.WriteFile(adb, []byte(script), 0o755))

	a := &ADB{Path: adb, Serial: "phone1"}
	must(t, a.StartHelper("com.sona.app"))
	r, err := NewRouter(Options{Dir: t.TempDir(), Package: "com.sona.app", ADB: a})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	apps, err := r.Apps()
	if err != nil {
		t.Fatal(err)
	}
	// From a computer, the app itself is listed too.
	if !slices.ContainsFunc(apps, func(a sona.App) bool { return a.ID == "com.sona.app" }) {
		t.Errorf("apps through adb: %+v", apps)
	}
	must(t, r.SetMuted("com.spotify.music", true))
	if got := h.lastApply(t)["apps"].([]any); len(got) != 1 {
		t.Errorf("sent %v", got)
	}

	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := string(b)
	if !strings.Contains(calls, "-s phone1 shell "+HelperCommand("com.sona.app")) {
		t.Errorf("the helper wasn't started:\n%s", calls)
	}
	// The port is forwarded once, not for each request.
	if n := strings.Count(calls, "forward tcp:0 tcp:"+strconv.Itoa(port)); n != 1 {
		t.Errorf("forwarded %d times:\n%s", n, calls)
	}
}

func TestOwnPackage(t *testing.T) {
	for cmdline, want := range map[string]string{
		"com.sona.app\x00":            "com.sona.app",
		"com.sona.app:background\x00": "com.sona.app",
		"/usr/bin/go\x00test\x00":     "",
		"":                            "",
	} {
		got, err := packageOf(cmdline)
		if got != want || (want == "") != errors.Is(err, sona.ErrInvalidConfig) {
			t.Errorf("packageOf(%q) = %q, %v; want %q", cmdline, got, err, want)
		}
	}
}

func TestSubscribeHearsChanges(t *testing.T) {
	r := newRouter(t, t.TempDir())
	changes, stop := r.Subscribe()
	defer stop()

	h := startFakeHelper(t, r)
	wait(t, changes, "the helper starting")
	waitFor(t, func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.watchers) == 1 })
	h.changed()
	wait(t, changes, "a change")
	h.stop()
	wait(t, changes, "the helper stopping")

	stop()
	select {
	case _, ok := <-changes:
		for ok {
			_, ok = <-changes
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the channel wasn't closed after stop")
	}
}

func TestHelperCommand(t *testing.T) {
	got := HelperCommand("com.sona.app")
	want := "CLASSPATH=$(pm path com.sona.app | head -n 1 | cut -d: -f2) setsid nohup app_process /system/bin io.github.lupppig.sona.helper.HelperMain com.sona.app </dev/null >/dev/null 2>&1 &"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestHalfwayIsAboutTwelveDecibelsDown(t *testing.T) {
	db := 20 * math.Log10(gain(appSettings{Volume: 0.5}))
	if math.Abs(db+12.04) > 0.01 {
		t.Errorf("half way is %.2f dB", db)
	}
	if g := gain(appSettings{Volume: 0.8, Muted: true}); g != 0 {
		t.Errorf("muted gain %v", g)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("no change for %s", what)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
