//go:build windows && (amd64 || arm64)

package wasapi

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lupppig/sona"
)

func TestSessions(t *testing.T) {
	requireHardware(t)
	helper := startToneProcess(t, 440)
	sessions, err := Sessions()
	if err != nil {
		t.Fatal(err)
	}
	// A process can have a session on each device it has played to; only
	// the one it is playing on now is active.
	found, active := false, false
	for _, s := range sessions {
		t.Logf("pid %6d active=%-5v %-30q %s", s.ProcessID, s.Active, filepath.Base(s.Executable), s.Device)
		if s.ProcessID == uint32(helper.Process.Pid) {
			found = true
			active = active || s.Active
			if exe, _ := os.Executable(); !strings.EqualFold(s.Executable, exe) {
				t.Errorf("helper executable %q, want %q", s.Executable, exe)
			}
		}
	}
	if !found {
		t.Errorf("no session for the tone helper (pid %d)", helper.Process.Pid)
	} else if !active {
		t.Error("no helper session is active while it plays")
	}
}

// TestProcessVolume sets the helper's session volume and checks both that
// Windows reports it and that the audio follows: process loopback captures
// after session volume, so a captured tone at half volume shows the float
// argument reached Windows intact.
func TestProcessVolume(t *testing.T) {
	requireHardware(t)
	const freq = 698.0
	helper := startToneProcess(t, freq)
	pid := uint32(helper.Process.Pid)
	// Windows remembers session volume per application; restore it before
	// the helper exits.
	t.Cleanup(func() {
		if err := SetProcessVolume(pid, 1); err != nil {
			t.Errorf("restoring volume: %v", err)
		}
	})
	if err := SetProcessVolume(pid, 0.5); err != nil {
		t.Fatal(err)
	}
	sessions, err := Sessions()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		if s.ProcessID == pid && math.Abs(float64(s.Volume)-0.5) > 1e-4 {
			t.Errorf("session on %s reports volume %v, want 0.5", s.Device, s.Volume)
		}
	}

	engine, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	c, err := CaptureProcess(engine, pid, CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rec := recordStream(t, engine, c.Stream(), time.Second)
	levels := toneLevel(rec[len(rec)/2:], c.Stream().Format(), freq)
	t.Logf("captured levels at volume 0.5: %.4f", levels)
	for _, l := range levels {
		if math.Abs(l-helperAmplitude/2) > helperAmplitude/20 {
			t.Errorf("captured level %.4f, want about %.3f", l, helperAmplitude/2)
		}
	}
}
