//go:build windows && (amd64 || arm64)

package wasapi

import (
	"math"
	"os"
	"sync"
	"testing"
	"time"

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
// timer delays audio but never loses it. It returns a function that stops
// the producer and waits for it.
func startProducer(stream *sona.Stream, gen func(frame int) float32) (stop func()) {
	f := stream.Format()
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		buf := make([]float32, f.SampleRate*f.Channels) // up to 1 s per tick
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		start, written := time.Now(), 0
		for {
			select {
			case <-done:
				return
			case <-tick.C:
			}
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
	return func() { close(done); wg.Wait() }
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
