//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"math"
	"os"
	"testing"
	"time"

	"github.com/lupppig/sona"
)

// TestMeters starts a tone helper after the meters are created, so it must
// be picked up by a rescan, and checks its level rises while it plays and
// is gone once it exits. It reads the helper's own session, so other audio
// playing on the machine doesn't affect the result.
func TestMeters(t *testing.T) {
	requireHardware(t)
	def := defaultDevice(t)
	m, err := NewMeters()
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err := m.Read(); err != nil {
		t.Fatal(err)
	}

	helper := startToneProcess(t, 440)
	pid := uint32(helper.Process.Pid)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The peak is that of the latest audio Windows processed, so a few
	// reads are needed to see the tone's crest.
	var proc, app, dev float32
	waitFor(t, 3*time.Second, "helper's level to rise", func(l Levels) bool {
		proc, app, dev = max(proc, l.Process(pid)), max(app, l.App(exe)), max(dev, l.Device(def.ID))
		return proc > helperAmplitude*0.8
	}, m)
	t.Logf("while playing: process %.4f, app %.4f, default device %s %.4f", proc, app, def.Name, dev)
	if proc > helperAmplitude*1.2 {
		t.Errorf("helper's level %.4f, want about %.2f", proc, helperAmplitude)
	}
	if app < proc {
		t.Errorf("app level %.4f below its process's %.4f", app, proc)
	}
	if dev == 0 {
		t.Errorf("default device level stayed 0 while the helper played on it")
	}

	helper.Process.Kill()
	helper.Wait()
	waitFor(t, 3*time.Second, "helper's level to fall", func(l Levels) bool {
		proc = l.Process(pid)
		return proc < helperAmplitude/100
	}, m)
	t.Logf("after the helper exited: process %.4f", proc)

	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if _, err := m.Read(); !errors.Is(err, sona.ErrClosed) {
		t.Errorf("Read after Close = %v, want ErrClosed", err)
	}
}

// TestDeviceMeterAlone checks a device's level is that of what plays on
// it. It picks an output with nothing audible on it, plays a tone there
// from this process, and expects the device to read about the tone's
// amplitude, then nothing once it stops. It skips if every output is
// playing something.
func TestDeviceMeterAlone(t *testing.T) {
	requireHardware(t)
	m, err := NewMeters()
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	devices, err := OutputDevices()
	if err != nil {
		t.Fatal(err)
	}
	// Half a second of each device's loudest peak.
	loudest := map[sona.DeviceID]float32{}
	for range 15 {
		l, err := m.Read()
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range devices {
			loudest[d.ID] = max(loudest[d.ID], l.Device(d.ID))
		}
		time.Sleep(33 * time.Millisecond)
	}
	var dev Device
	for _, d := range devices {
		t.Logf("%s: %.4f before", d.Name, loudest[d.ID])
		if dev.ID == "" && loudest[d.ID] < helperAmplitude/20 {
			dev = d
		}
	}
	if dev.ID == "" {
		t.Skip("every output is playing something; pause other audio to run this test")
	}

	engine, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	backend, err := Start(engine, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	stream, err := engine.OpenStream(sona.StreamConfig{Name: "tone", Format: dev.Format, TargetLatency: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SetOutputs(dev.ID); err != nil {
		t.Fatal(err)
	}
	rate := float64(dev.Format.SampleRate)
	stop := startProducer(stream, func(n int) float32 {
		// 997 Hz, so the peak is reached across a read's window.
		return float32(helperAmplitude * math.Sin(2*math.Pi*997*float64(n)/rate))
	})

	var level float32
	waitFor(t, 3*time.Second, "the device's level to rise", func(l Levels) bool {
		level = max(level, l.Device(dev.ID))
		return level > helperAmplitude*0.8
	}, m)
	for range 15 { // a few more reads, to see the crest
		l, _ := m.Read()
		level = max(level, l.Device(dev.ID))
		time.Sleep(33 * time.Millisecond)
	}
	t.Logf("%s: %.4f while a tone of amplitude %.2f played on it", dev.Name, level, helperAmplitude)
	if level > helperAmplitude*1.2 {
		t.Errorf("device level %.4f, want about %.2f", level, helperAmplitude)
	}

	stop()
	stream.Close()
	waitFor(t, 3*time.Second, "the device's level to fall", func(l Levels) bool {
		level = l.Device(dev.ID)
		return level < helperAmplitude/20
	}, m)
	t.Logf("%s: %.4f after the tone stopped", dev.Name, level)
}

// waitFor reads m about 30 times a second, as a UI would, until ok
// reports true, and fails the test if it doesn't within d.
func waitFor(t *testing.T, d time.Duration, what string, ok func(Levels) bool, m *Meters) {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		l, err := m.Read()
		if err != nil {
			t.Fatal(err)
		}
		if ok(l) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", d, what)
		}
		time.Sleep(33 * time.Millisecond)
	}
}

// TestMetersReadIsCheap checks that reads between rescans don't
// re-enumerate: they must be much faster than a rescan.
func TestMetersReadIsCheap(t *testing.T) {
	requireHardware(t)
	m, err := NewMeters()
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	start := time.Now()
	if _, err := m.Read(); err != nil { // scans
		t.Fatal(err)
	}
	scan := time.Since(start)
	const n = 20
	start = time.Now()
	for i := 0; i < n; i++ {
		if _, err := m.Read(); err != nil {
			t.Fatal(err)
		}
	}
	per := time.Since(start) / n
	t.Logf("first read (with scan) %v, later reads %v each", scan, per)
	if per > 5*time.Millisecond {
		t.Errorf("a read takes %v, too slow to poll at display rate", per)
	}
}
