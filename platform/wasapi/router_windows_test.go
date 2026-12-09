//go:build windows && (amd64 || arm64)

package wasapi

import (
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lupppig/sona"
)

func TestAppName(t *testing.T) {
	if name := AppName(`C:\Windows\explorer.exe`); name != "Windows Explorer" && name != "explorer" {
		t.Errorf("AppName(explorer.exe) = %q", name)
	}
	if name := AppName(`C:\no\such\Thing.exe`); name != "Thing" {
		t.Errorf("AppName of a missing file = %q, want the file name", name)
	}
}

// TestRouter drives a Router through the routing cases on the default
// device helper: move only, move plus a copy, the application restarting,
// and returning it to the default device. At each step it checks where the
// tone is actually played.
func TestRouter(t *testing.T) {
	requireHardware(t)
	def, other := defaultDevice(t), otherDevice(t)
	withAppOutputCleared(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	engine, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	log := slog.New(slog.NewTextHandler(testWriter{t}, nil))
	backend, err := Start(engine, Options{Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()

	const freq = absentFreq
	requireQuietAt(t, def, freq)
	helper := startDefaultToneProcess(t, freq)
	helper.play(t)
	router, err := NewRouter(engine, RouterOptions{Logger: log, PollInterval: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer router.Close()

	app := findRouterApp(t, router, exe)
	if !app.Playing || app.Route != nil {
		t.Fatalf("helper app before routing: %+v", app)
	}

	level := func(id sona.DeviceID) float64 { return meanToneLevel(t, id, freq) }
	expect := func(step string, onDefault, onOther bool) {
		t.Helper()
		time.Sleep(time.Second)
		d, o := level(def.ID), level(other.ID)
		t.Logf("%s: tone %.4f on %s, %.4f on %s", step, d, def.Name, o, other.Name)
		for _, c := range []struct {
			want  bool
			level float64
			name  string
		}{{onDefault, d, def.Name}, {onOther, o, other.Name}} {
			if c.want && c.level < helperAmplitude*0.7 {
				t.Errorf("%s: tone missing on %s (%.4f)", step, c.name, c.level)
			}
			if !c.want && c.level > helperAmplitude/20 {
				t.Errorf("%s: tone unexpectedly on %s (%.4f)", step, c.name, c.level)
			}
		}
	}

	if err := router.SetRoute(exe, other.ID); err != nil {
		t.Fatal(err)
	}
	expect("moved", false, true)

	if err := router.SetRoute(exe, other.ID, def.ID); err != nil {
		t.Fatal(err)
	}
	expect("moved and copied", true, true)
	if app := findRouterApp(t, router, exe); !slices.Equal(app.Route, []sona.DeviceID{other.ID, def.ID}) || app.Err != nil {
		t.Errorf("app after routing: route %v, err %v", app.Route, app.Err)
	}

	// The application restarts: the copy must follow the new process.
	helper.Process.Kill()
	helper = startDefaultToneProcess(t, freq)
	helper.play(t)
	expect("restarted", true, true)

	if err := router.SetRoute(exe); err != nil {
		t.Fatal(err)
	}
	expect("returned to default", true, false)
	if id, err := AppOutput(uint32(helper.Process.Pid)); err != nil || id != "" {
		t.Errorf("AppOutput after removing the route = %q, %v", id, err)
	}

	if err := router.Close(); err != nil {
		t.Fatal(err)
	}
	if n := len(engine.Stats().Streams); n != 0 {
		t.Errorf("%d capture streams left after Close", n)
	}
}

func findRouterApp(t *testing.T, r *Router, exe string) sona.App {
	t.Helper()
	apps, err := r.Apps()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range apps {
		if strings.EqualFold(a.ID, exe) {
			return a
		}
	}
	t.Fatalf("router does not list %s; apps: %+v", exe, apps)
	return sona.App{}
}
