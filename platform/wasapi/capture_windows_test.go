//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/lupppig/sona"
)

// recordStream routes stream to a host-driven output and renders it in
// real time for d, returning what was rendered.
func recordStream(t *testing.T, engine *sona.Engine, stream *sona.Stream, d time.Duration) []float32 {
	t.Helper()
	f := stream.Format()
	out, err := engine.AddOutput(sona.OutputConfig{ID: "probe", Name: "probe", Format: f})
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := stream.SetOutputs("probe"); err != nil {
		t.Fatal(err)
	}
	total := int(d.Seconds() * float64(f.SampleRate))
	rec := make([]float32, 0, total*f.Channels)
	start := time.Now()
	for done := 0; done < total; time.Sleep(5 * time.Millisecond) {
		due := min(int(time.Since(start).Seconds()*float64(f.SampleRate)), total)
		if due > done {
			buf := make([]float32, (due-done)*f.Channels)
			out.Render(buf)
			rec = append(rec, buf...)
			done = due
		}
	}
	return rec
}

// toneLevel returns the amplitude of the best-fitting sine near freq in
// each 200 ms window of x. Both ends of a capture are clocked by drift
// correction, which may shift pitch by up to 0.2% each, so nearby
// frequencies are searched.
func toneLevel(x []float32, f sona.Format, freq float64) []float64 {
	ch, rate := f.Channels, float64(f.SampleRate)
	window := f.SampleRate / 5 * ch
	var levels []float64
	for start := 0; start+window <= len(x); start += window {
		best := 0.0
		for g := freq * 0.995; g <= freq*1.005; g += 0.1 {
			if a, _ := fitSine(x[start:start+window], ch, g, rate); a > best {
				best = a
			}
		}
		levels = append(levels, best)
	}
	return levels
}

// TestCaptureProcess captures the tone helper and checks the tone arrives
// at the level it was played.
//
// It then mutes the helper's sessions, as the Windows volume mixer does,
// and checks the capture goes silent. Process loopback taps audio after
// session volume, so Sona cannot stop a captured application playing on its
// original device by muting it there: the capture would be muted too. This
// test pins that behaviour, which docs/TECHNICAL_DESIGN.md relies on.
func TestCaptureProcess(t *testing.T) {
	requireHardware(t)
	const freq = 660.0
	helper := startToneProcess(t, freq)
	pid := uint32(helper.Process.Pid)
	// Windows remembers session mute per application, so undo it before
	// the helper exits (cleanups run in reverse), and in case an earlier
	// run was interrupted while it was muted.
	setSessionsMuted(t, pid, false)
	t.Cleanup(func() { setSessionsMuted(t, pid, false) })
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
	t.Logf("capturing %q as %v", c.Stream().Name(), c.Stream().Format())

	rec := recordStream(t, engine, c.Stream(), 1500*time.Millisecond)
	levels := toneLevel(rec[len(rec)/3:], c.Stream().Format(), freq) // skip prebuffering and fade-in
	t.Logf("captured levels %.4f", levels)
	for _, l := range levels {
		if l < helperAmplitude*0.8 || l > helperAmplitude*1.25 {
			t.Errorf("captured tone level %.4f, want about %.2f", l, helperAmplitude)
		}
	}
	if n := c.Discontinuities(); n != 0 {
		t.Errorf("%d capture discontinuities", n)
	}

	if n := setSessionsMuted(t, pid, true); n == 0 {
		t.Fatal("helper has no sessions to mute")
	}
	time.Sleep(100 * time.Millisecond)
	rec = recordStream(t, engine, c.Stream(), time.Second)
	muted := toneLevel(rec[len(rec)/5:], c.Stream().Format(), freq) // skip audio queued before the mute
	t.Logf("levels with the source session muted: %.4f", muted)
	for _, l := range muted {
		if l > helperAmplitude/1000 {
			t.Errorf("captured tone level %.4f with the source muted; process loopback is expected to capture after session volume", l)
		}
	}
}

func setSessionsMuted(t *testing.T, pid uint32, muted bool) int {
	t.Helper()
	iidISimpleAudioVolume := mustGUID("87CE5498-68D6-44E5-9215-6DA47EF883D8")
	const volSetMute = 5
	leave, err := enterMTA()
	if err != nil {
		t.Fatal(err)
	}
	defer leave()
	en, err := newEnumerator()
	if err != nil {
		t.Fatal(err)
	}
	defer release(en)
	n := 0
	var mute uintptr
	if muted {
		mute = 1
	}
	err = eachSession(en, func(_ sona.DeviceID, ctl comObject) error {
		var sessionPID uint32
		if err := check("GetProcessId", comCall(ctl, sessGetProcessID, uintptr(unsafe.Pointer(&sessionPID)))); err != nil || sessionPID != pid {
			return nil
		}
		vol, err := queryInterface(ctl, &iidISimpleAudioVolume)
		if err != nil {
			return err
		}
		defer release(vol)
		n++
		return check("ISimpleAudioVolume.SetMute", comCall(vol, volSetMute, mute, 0))
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCaptureEndsWhenProcessExits(t *testing.T) {
	requireHardware(t)
	helper := startToneProcess(t, 440)
	engine, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	c, err := CaptureProcess(engine, uint32(helper.Process.Pid), CaptureOptions{Name: "helper"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	helper.Process.Kill()
	select {
	case <-c.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("capture still running 3 s after the process was killed")
	}
	if !errors.Is(c.Err(), ErrProcessExited) {
		t.Errorf("Err() = %v, want ErrProcessExited", c.Err())
	}
	if n := len(engine.Stats().Streams); n != 0 {
		t.Errorf("%d streams left open after the capture ended", n)
	}
}

func TestCaptureStopsWhenStreamCloses(t *testing.T) {
	requireHardware(t)
	helper := startToneProcess(t, 440)
	engine, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	c, err := CaptureProcess(engine, uint32(helper.Process.Pid), CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c.Stream().Close()
	select {
	case <-c.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("capture still running 3 s after its stream was closed")
	}
	if !errors.Is(c.Err(), sona.ErrClosed) {
		t.Errorf("Err() = %v, want sona.ErrClosed", c.Err())
	}
	if err := c.Close(); err != nil {
		t.Errorf("Close after the capture ended: %v", err)
	}
}

func TestCaptureRefusesOwnProcess(t *testing.T) {
	engine, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if _, err := CaptureProcess(engine, uint32(os.Getpid()), CaptureOptions{}); err == nil {
		t.Fatal("capturing the calling process was allowed")
	}
	if _, err := CaptureProcess(engine, 1, CaptureOptions{Format: sona.Format{SampleRate: 48000, Channels: 6}}); !errors.Is(err, sona.ErrInvalidConfig) {
		t.Fatalf("6-channel capture: %v, want ErrInvalidConfig", err)
	}
}

// TestCaptureCallsDoNotAllocate checks one iteration of the capture loop:
// the wait and the packet drain into a routed stream.
func TestCaptureCallsDoNotAllocate(t *testing.T) {
	requireHardware(t)
	helper := startToneProcess(t, 440)
	engine, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	format := sona.Format{SampleRate: 48000, Channels: 2}
	stream, err := engine.OpenStream(sona.StreamConfig{Name: "alloc", Format: format})
	if err != nil {
		t.Fatal(err)
	}
	out, err := engine.AddOutput(sona.OutputConfig{ID: "sink", Format: format})
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := stream.SetOutputs("sink"); err != nil {
		t.Fatal(err)
	}

	leave, err := enterMTA()
	if err != nil {
		t.Fatal(err)
	}
	defer leave()
	client, err := activateProcessLoopback(uint32(helper.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	s, err := initStream(client, format, channelMask(2), iidIAudioCaptureClient, streamFlagsLoopback|streamFlagsEventCallback, captureBufferDuration)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	proc, err := syscall.OpenProcess(synchronize, false, uint32(helper.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(proc)
	c := &Capture{stream: stream, handles: [2]syscall.Handle{s.event, proc}, zeros: make([]float32, int(s.bufferFrames)*2)}
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
	sink := make([]float32, 4096)
	allocs := testing.AllocsPerRun(50, func() {
		if r, errno := c.wait(); r != 0 {
			t.Fatalf("wait returned %d (%v)", r, errno)
		}
		if err := c.drain(s); err != nil {
			t.Fatal(err)
		}
		out.Render(sink) // keep the route queue from overflowing
	})
	if allocs != 0 {
		t.Errorf("capture loop allocated %.1f times per packet", allocs)
	}
}
