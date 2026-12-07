//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/lupppig/sona"
)

// These tests use the machine's real audio devices and, in the playback
// test, briefly play a quiet tone. They only run when SONA_HW_TEST is set.
func requireHardware(t *testing.T) {
	t.Helper()
	if os.Getenv("SONA_HW_TEST") == "" {
		t.Skip("set SONA_HW_TEST=1 to run against real audio devices")
	}
}

func defaultDevice(t *testing.T) Device {
	t.Helper()
	devices, err := OutputDevices()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range devices {
		if d.Default {
			return d
		}
	}
	t.Skip("no default output device")
	return Device{}
}

func TestOutputDevices(t *testing.T) {
	requireHardware(t)
	devices, err := OutputDevices()
	if err != nil {
		t.Fatal(err)
	}
	defaults := 0
	for _, d := range devices {
		t.Logf("%-45q %v default=%v id=%s", d.Name, d.Format, d.Default, d.ID)
		if d.ID == "" || d.Name == "" {
			t.Errorf("device with empty ID or name: %+v", d)
		}
		if err := d.Format.Validate(); err != nil {
			t.Errorf("%s: %v", d.Name, err)
		}
		if d.Default {
			defaults++
		}
	}
	if len(devices) > 0 && defaults != 1 {
		t.Errorf("%d default devices, want 1", defaults)
	}
}

// TestPlaybackReachesDevice plays a tone through the engine to the default
// device and checks, by loopback-capturing that device, that the tone is
// what Windows actually mixed.
func TestPlaybackReachesDevice(t *testing.T) {
	requireHardware(t)
	dev := defaultDevice(t)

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

	const freq, amp = 997.0, 0.1
	rate := float64(dev.Format.SampleRate)
	stop := startProducer(stream, func(n int) float32 {
		return float32(amp * math.Sin(2*math.Pi*freq*float64(n)/rate))
	})

	time.Sleep(300 * time.Millisecond) // past prebuffering and fade-in
	captured, format := captureLoopback(t, dev.ID, time.Second)
	stop()

	for _, r := range engine.Stats().Streams[0].Routes {
		t.Logf("route: %+v", r)
	}

	// Analyse short windows: drift correction may shift pitch by up to
	// clock.MaxAdjustment (0.2%) while it settles, and a 1 Hz error would
	// cancel most of a sine fitted over a whole second. Other applications
	// playing on the device add to the residual but barely move the fit.
	ch, rate := format.Channels, float64(format.SampleRate)
	window := format.SampleRate / 5 * ch
	if len(captured) < 3*window {
		t.Fatalf("captured only %d frames", len(captured)/ch)
	}
	for start := 0; start+window <= len(captured); start += window {
		seg := captured[start : start+window]
		best, bestF := 0.0, 0.0
		for f := freq * 0.997; f <= freq*1.003; f += 0.1 {
			if a, _ := fitSine(seg, ch, f, rate); a > best {
				best, bestF = a, f
			}
		}
		t.Logf("window at %.1f s: %.1f Hz, amplitude %.4f", float64(start/ch)/rate, bestF, best)
		// Loopback taps the mix before hardware endpoint volume.
		if best < amp*0.8 || best > amp*1.25 {
			t.Errorf("tone amplitude %.4f in loopback capture, want about %.2f", best, amp)
		}
	}
}

// TestLiveStreamOnDevice checks drift correction against a real device
// clock: a live stream fed from the system clock must settle and then run
// without underruns or overruns. It plays silence for about 20 seconds.
func TestLiveStreamOnDevice(t *testing.T) {
	requireHardware(t)
	dev := defaultDevice(t)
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
	stream, err := engine.OpenStream(sona.StreamConfig{Name: "silence", Format: dev.Format, TargetLatency: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SetOutputs(dev.ID); err != nil {
		t.Fatal(err)
	}
	stop := startProducer(stream, func(int) float32 { return 0 })
	defer stop()

	route := func() sona.RouteStats { return engine.Stats().Streams[0].Routes[0] }
	time.Sleep(8 * time.Second) // settling
	settled := route()
	var adj []float64
	for i := 0; i < 12; i++ {
		time.Sleep(time.Second)
		r := route()
		adj = append(adj, r.RateAdjustmentPPM)
		t.Logf("fill %4d frames, correction %+7.1f ppm", r.BufferedFrames, r.RateAdjustmentPPM)
	}
	end := route()
	if end.UnderrunFrames != settled.UnderrunFrames || end.OverrunFrames != settled.OverrunFrames {
		t.Errorf("after settling: underruns %d -> %d, overruns %d -> %d",
			settled.UnderrunFrames, end.UnderrunFrames, settled.OverrunFrames, end.OverrunFrames)
	}
}

// startProducer writes gen's samples to stream as a live source paced by
// the system clock: each tick writes however many frames are due, so a late
// tick delays audio but never loses it. It returns a function that stops
// the producer and waits for it.
//
// It runs the way a capture thread does, so that tests measure Sona rather
// than the test's scheduling: on its own OS thread registered with MMCSS,
// woken by a high-resolution Windows timer rather than Go's timers, whose
// wakeups pass through a normal-priority thread.
func startProducer(stream *sona.Stream, gen func(frame int) float32) (stop func()) {
	f := stream.Format()
	var stopped atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		revert := enterProAudio()
		defer revert()
		timer, err := newPeriodicTimer(5 * time.Millisecond)
		if err != nil {
			panic(fmt.Sprintf("producer timer: %v", err))
		}
		defer syscall.CloseHandle(timer)

		buf := make([]float32, f.SampleRate*f.Channels) // up to 1 s per tick
		start, written := time.Now(), 0
		for !stopped.Load() {
			syscall.WaitForSingleObject(timer, 100)
			due := min(int(time.Since(start).Seconds()*float64(f.SampleRate))-written, f.SampleRate)
			for i := 0; i < due; i++ {
				v := gen(written + i)
				for c := 0; c < f.Channels; c++ {
					buf[i*f.Channels+c] = v
				}
			}
			_ = stream.Write(buf[:due*f.Channels])
			written += due
		}
	}()
	return func() { stopped.Store(true); wg.Wait() }
}

var (
	procCreateWaitableTimerExW = kernel32.NewProc("CreateWaitableTimerExW")
	procSetWaitableTimer       = kernel32.NewProc("SetWaitableTimer")
)

// newPeriodicTimer returns a high-resolution waitable timer that is
// signalled every period (whole milliseconds).
func newPeriodicTimer(period time.Duration) (syscall.Handle, error) {
	const (
		createWaitableTimerHighResolution = 0x2
		timerAllAccess                    = 0x1F0003
	)
	h, _, err := procCreateWaitableTimerExW.Call(0, 0, createWaitableTimerHighResolution, timerAllAccess)
	if h == 0 {
		return 0, err
	}
	due := -int64(period / 100) // relative, in 100 ns units
	if ok, _, err := procSetWaitableTimer.Call(h, uintptr(unsafe.Pointer(&due)), uintptr(period/time.Millisecond), 0, 0, 0); ok == 0 {
		syscall.CloseHandle(syscall.Handle(h))
		return 0, err
	}
	return syscall.Handle(h), nil
}

// TestStartClose checks that a backend releases its devices and outputs on
// Close and that the cycle can repeat.
func TestStartClose(t *testing.T) {
	requireHardware(t)
	engine, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	for i := 0; i < 3; i++ {
		b, err := Start(engine, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Devices()) == 0 || len(engine.Devices()) != len(b.Devices()) {
			t.Fatalf("cycle %d: backend has %d devices, engine %d", i, len(b.Devices()), len(engine.Devices()))
		}
		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
		if n := len(engine.Devices()); n != 0 {
			t.Fatalf("cycle %d: %d outputs left in the engine after Close", i, n)
		}
	}
}

// TestHotPlug is interactive: while it runs, unplug an output device and
// plug it back in. It checks that the device's output is removed and
// re-added and that a stream routed to it resumes. Enable it with
// SONA_HW_HOTPLUG=1; it waits up to two minutes.
func TestHotPlug(t *testing.T) {
	requireHardware(t)
	if os.Getenv("SONA_HW_HOTPLUG") == "" {
		t.Skip("set SONA_HW_HOTPLUG=1 and unplug/replug a device during the test")
	}
	engine, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	events, cancel := engine.Subscribe(64)
	defer cancel()
	backend, err := Start(engine, Options{Logger: slog.New(slog.NewTextHandler(testWriter{t}, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()

	// One silent stream per device, so every device has a route to restore.
	names := map[sona.DeviceID]string{}
	streams := map[sona.DeviceID]*sona.Stream{}
	for _, d := range backend.Devices() {
		names[d.ID] = d.Name
		s, err := engine.OpenStream(sona.StreamConfig{Name: d.Name, Format: d.Format})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetOutputs(d.ID); err != nil {
			t.Fatal(err)
		}
		streams[d.ID] = s
	}
	t.Logf("watching %d devices; unplug one and plug it back in", len(names))

	removed := sona.DeviceID("")
	deadline := time.After(2 * time.Minute)
	for {
		select {
		case <-deadline:
			t.Fatal("no device was removed and re-added within two minutes")
		case ev := <-events:
			t.Logf("event %v device %q (%s)", ev.Kind, ev.Device, names[ev.Device])
			switch {
			case ev.Kind == sona.EventDeviceRemoved && removed == "":
				removed = ev.Device
			case ev.Kind == sona.EventDeviceAdded && ev.Device == removed:
				// Give the render thread a few periods, then check the route
				// is live and the device is being rendered.
				time.Sleep(500 * time.Millisecond)
				var rendered uint64
				for _, d := range engine.Stats().Devices {
					if d.ID == removed {
						rendered = d.FramesRendered
					}
				}
				r := engine.Stats()
				for _, s := range r.Streams {
					if s.ID == streams[removed].ID() && !s.Routes[0].Connected {
						t.Fatal("route not reconnected after the device returned")
					}
				}
				if rendered == 0 {
					t.Fatal("re-added device is not being rendered")
				}
				t.Logf("%s returned; route reconnected, %d frames rendered since", names[removed], rendered)
				return
			}
		}
	}
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// TestRenderCallsDoNotAllocate checks the per-period WASAPI calls the
// render loop makes.
func TestRenderCallsDoNotAllocate(t *testing.T) {
	requireHardware(t)
	dev := defaultDevice(t)
	leave, err := enterMTA()
	if err != nil {
		t.Fatal(err)
	}
	defer leave()
	s, err := openDeviceStream(dev.ID, DefaultBufferDuration)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()

	allocs := testing.AllocsPerRun(50, func() {
		n, err := s.writable()
		if err != nil || n == 0 {
			return
		}
		if _, err := s.renderBuffer(n); err != nil {
			return
		}
		_ = s.releaseRender(n, true)
	})
	if allocs != 0 {
		t.Errorf("render calls allocated %.1f times per period", allocs)
	}
}

// captureLoopback records what device id plays for d.
func captureLoopback(t *testing.T, id sona.DeviceID, d time.Duration) ([]float32, sona.Format) {
	t.Helper()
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
	dev, err := deviceByID(en, id)
	if err != nil {
		t.Fatal(err)
	}
	defer release(dev)
	s, err := openLoopbackStream(dev, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.start(); err != nil {
		t.Fatal(err)
	}

	var out []float32
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		for {
			n, err := s.nextPacket()
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				break
			}
			buf, silent, err := s.captureBuffer()
			if err != nil {
				t.Fatal(err)
			}
			if silent {
				out = append(out, make([]float32, len(buf))...)
			} else {
				out = append(out, buf...)
			}
			if err := s.releaseCapture(int(s.frames)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out, s.format
}

// fitSine returns the amplitude of the best-fitting sine at freq in channel
// 0 and the residual relative to it in dB.
func fitSine(x []float32, channels int, freq, rate float64) (amp, residualDB float64) {
	var ss, sc, cc, ys, yc float64
	n := len(x) / channels
	for i := 0; i < n; i++ {
		s, c := math.Sincos(2 * math.Pi * freq * float64(i) / rate)
		y := float64(x[i*channels])
		ss, sc, cc, ys, yc = ss+s*s, sc+s*c, cc+c*c, ys+y*s, yc+y*c
	}
	det := ss*cc - sc*sc
	a, b := (ys*cc-yc*sc)/det, (yc*ss-ys*sc)/det
	var res, sig float64
	for i := 0; i < n; i++ {
		s, c := math.Sincos(2 * math.Pi * freq * float64(i) / rate)
		fit := a*s + b*c
		d := float64(x[i*channels]) - fit
		res, sig = res+d*d, sig+fit*fit
	}
	return math.Hypot(a, b), 10 * math.Log10(res/sig)
}

// TestIdleDevicesAreClosed checks through Windows that the backend only
// has a stream open on a device while something is routed to it.
func TestIdleDevicesAreClosed(t *testing.T) {
	requireHardware(t)
	dev := defaultDevice(t)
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

	activeOn := func() []sona.DeviceID {
		sessions, err := Sessions()
		if err != nil {
			t.Fatal(err)
		}
		var on []sona.DeviceID
		for _, s := range sessions {
			if s.ProcessID == uint32(os.Getpid()) && s.Active {
				on = append(on, s.Device)
			}
		}
		return on
	}
	time.Sleep(200 * time.Millisecond)
	if on := activeOn(); len(on) != 0 {
		t.Fatalf("with nothing routed, streams are open on %v", on)
	}

	stream, err := engine.OpenStream(sona.StreamConfig{Name: "s", Format: dev.Format})
	if err != nil {
		t.Fatal(err)
	}
	opened := time.Now()
	if err := stream.SetOutputs(dev.ID); err != nil {
		t.Fatal(err)
	}
	for !slices.Equal(activeOn(), []sona.DeviceID{dev.ID}) {
		if time.Since(opened) > time.Second {
			t.Fatalf("routed device not opened within 1 s; streams open on %v", activeOn())
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("device opened %v after routing", time.Since(opened).Round(time.Millisecond))

	if err := stream.SetOutputs(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(idleGrace + time.Second)
	if on := activeOn(); len(on) != 0 {
		t.Fatalf("%v after unrouting, streams are still open on %v", idleGrace+time.Second, on)
	}
}

// TestDeviceRetriesAfterFailure injects open failures into a routed
// device, first while it plays and then while it is reopened, and checks
// that the backend backs off between attempts and recovers once the device
// opens again.
func TestDeviceRetriesAfterFailure(t *testing.T) {
	requireHardware(t)
	dev := defaultDevice(t)

	// Calls to the default device: the first is Start's probe, the second
	// the open for playing once routed. Fail that one and the next two
	// probes; the fourth retry succeeds.
	var mu sync.Mutex
	var attempts []time.Time
	openDevice = func(id sona.DeviceID, d time.Duration) (*audioStream, error) {
		if id == dev.ID {
			mu.Lock()
			attempts = append(attempts, time.Now())
			n := len(attempts)
			mu.Unlock()
			if n >= 2 && n <= 4 {
				return nil, &hresultError{op: "injected", hr: audclntEDeviceInUse}
			}
		}
		return openDeviceStream(id, d)
	}
	t.Cleanup(func() { openDevice = openDeviceStream })

	engine, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	backend, err := Start(engine, Options{Logger: slog.New(slog.NewTextHandler(testWriter{t}, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()

	stream, err := engine.OpenStream(sona.StreamConfig{Name: "s", Format: dev.Format})
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SetOutputs(dev.ID); err != nil {
		t.Fatal(err)
	}
	rendered := func() uint64 {
		for _, d := range engine.Stats().Devices {
			if d.ID == dev.ID {
				return d.FramesRendered
			}
		}
		return 0
	}
	// Backoff after failures 1, 2 and 3: immediate, 0.5 s and 1 s.
	deadline := time.Now().Add(5 * time.Second)
	for rendered() == 0 {
		if time.Now().After(deadline) {
			mu.Lock()
			n := len(attempts)
			mu.Unlock()
			t.Fatalf("device not playing 5 s after injected failures; %d opens", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(attempts) < 6 {
		t.Fatalf("recovered after %d opens, want probe, play, two failed probes, probe, play", len(attempts))
	}
	gaps := []time.Duration{attempts[3].Sub(attempts[2]), attempts[4].Sub(attempts[3])}
	t.Logf("%d opens; gaps after the 2nd and 3rd failures: %v", len(attempts), gaps)
	if gaps[0] < retryDelay(2) || gaps[1] < retryDelay(3) {
		t.Errorf("retries did not back off: gaps %v, want at least %v and %v", gaps, retryDelay(2), retryDelay(3))
	}
}

// TestStalledDeviceIsDetected runs the render loop on a stream that was
// never started, so Windows never asks it for audio, as a stalled driver
// would behave.
func TestStalledDeviceIsDetected(t *testing.T) {
	requireHardware(t)
	dev := defaultDevice(t)
	engine, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	out, err := engine.AddOutput(sona.OutputConfig{ID: dev.ID, Format: dev.Format})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := engine.OpenStream(sona.StreamConfig{Name: "s", Format: dev.Format})
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SetOutputs(dev.ID); err != nil {
		t.Fatal(err)
	}

	leave, err := enterMTA()
	if err != nil {
		t.Fatal(err)
	}
	defer leave()
	s, err := openDeviceStream(dev.ID, DefaultBufferDuration)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	var stop atomic.Bool
	start := time.Now()
	err = renderLoop(s, out, &stop)
	if !errors.Is(err, errStalled) {
		t.Fatalf("render loop returned %v, want errStalled", err)
	}
	if took := time.Since(start); took < stallTimeout || took > stallTimeout+2*time.Second {
		t.Errorf("stall detected after %v, want about %v", took, stallTimeout)
	}
}

func TestRetryDelay(t *testing.T) {
	want := []time.Duration{0, 0, 500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second,
		8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second}
	for n, w := range want {
		if got := retryDelay(n); got != w {
			t.Errorf("retryDelay(%d) = %v, want %v", n, got, w)
		}
	}
	if got := retryDelay(100); got != maxRetryDelay {
		t.Errorf("retryDelay(100) = %v, want %v", got, maxRetryDelay)
	}
}
