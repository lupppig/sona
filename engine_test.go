package sona_test

import (
	"errors"
	"math"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/lupppig/sona"
)

var (
	stereo48 = sona.Format{SampleRate: 48000, Channels: 2}
	mono48   = sona.Format{SampleRate: 48000, Channels: 1}
)

const block = 256

func newEngine(t testing.TB, cfg sona.Config) *sona.Engine {
	t.Helper()
	e, err := sona.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e
}

func openStream(t testing.TB, e *sona.Engine, name string, f sona.Format) *sona.Stream {
	t.Helper()
	s, err := e.OpenStream(sona.StreamConfig{Name: name, Format: f})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func addOutput(t testing.TB, e *sona.Engine, id sona.DeviceID, f sona.Format) *sona.Output {
	t.Helper()
	o, err := e.AddOutput(sona.OutputConfig{ID: id, Name: string(id), Format: f})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func constant(frames, channels int, v float32) []float32 {
	b := make([]float32, frames*channels)
	for i := range b {
		b[i] = v
	}
	return b
}

func render(o *sona.Output, frames int) []float32 {
	b := make([]float32, frames*o.Format().Channels)
	o.Render(b)
	return b
}

func mustWrite(t testing.TB, s *sona.Stream, samples []float32) {
	t.Helper()
	if err := s.Write(samples); err != nil {
		t.Fatal(err)
	}
}

// settle pushes one block through so the route's fade-in has completed and
// later blocks render at exactly the configured gain.
func settle(t testing.TB, s *sona.Stream, o *sona.Output) {
	t.Helper()
	mustWrite(t, s, constant(block, s.Format().Channels, 0))
	render(o, block)
}

func assertAll(t testing.TB, got []float32, want float32) {
	t.Helper()
	for i, v := range got {
		if math.Abs(float64(v-want)) > 1e-6 {
			t.Fatalf("sample %d = %v, want %v", i, v, want)
		}
	}
}

func routeStats(t testing.TB, e *sona.Engine, id sona.StreamID, dev sona.DeviceID) sona.RouteStats {
	t.Helper()
	for _, s := range e.Stats().Streams {
		if s.ID != id {
			continue
		}
		for _, r := range s.Routes {
			if r.Device == dev {
				return r
			}
		}
	}
	t.Fatalf("no route stats for stream %d -> %q", id, dev)
	return sona.RouteStats{}
}

func TestConfigValidation(t *testing.T) {
	if _, err := sona.New(sona.Config{BufferFrames: 8}); !errors.Is(err, sona.ErrInvalidConfig) {
		t.Errorf("New with tiny buffer: err = %v, want ErrInvalidConfig", err)
	}
	e := newEngine(t, sona.Config{})
	for _, f := range []sona.Format{{SampleRate: 0, Channels: 2}, {SampleRate: 48000, Channels: 0}, {SampleRate: 48000, Channels: 9}} {
		if _, err := e.OpenStream(sona.StreamConfig{Format: f}); !errors.Is(err, sona.ErrInvalidConfig) {
			t.Errorf("OpenStream(%v): err = %v, want ErrInvalidConfig", f, err)
		}
	}
	if _, err := e.AddOutput(sona.OutputConfig{Format: stereo48}); !errors.Is(err, sona.ErrInvalidConfig) {
		t.Errorf("AddOutput with empty ID: err = %v, want ErrInvalidConfig", err)
	}
	addOutput(t, e, "a", stereo48)
	if _, err := e.AddOutput(sona.OutputConfig{ID: "a", Format: stereo48}); !errors.Is(err, sona.ErrDeviceExists) {
		t.Errorf("duplicate AddOutput: err = %v, want ErrDeviceExists", err)
	}
	s := openStream(t, e, "s", stereo48)
	for _, v := range []float32{-0.1, sona.MaxVolume + 1, float32(math.NaN())} {
		if err := s.SetVolume(v); !errors.Is(err, sona.ErrInvalidConfig) {
			t.Errorf("SetVolume(%v): err = %v, want ErrInvalidConfig", v, err)
		}
	}
	if err := s.Write(make([]float32, 3)); !errors.Is(err, sona.ErrBufferLength) {
		t.Errorf("Write of 1.5 frames: err = %v, want ErrBufferLength", err)
	}
}

func TestUnroutedAudioIsDiscarded(t *testing.T) {
	e := newEngine(t, sona.Config{})
	s := openStream(t, e, "s", stereo48)
	o := addOutput(t, e, "out", stereo48)
	mustWrite(t, s, constant(block, 2, 0.5))
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}
	assertAll(t, render(o, block), 0)
}

func TestRenderPreservesSamples(t *testing.T) {
	e := newEngine(t, sona.Config{})
	s := openStream(t, e, "s", stereo48)
	o := addOutput(t, e, "out", stereo48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}
	settle(t, s, o)

	in := make([]float32, block*2)
	for i := range in {
		in[i] = float32(i%97)/97 - 0.5
	}
	mustWrite(t, s, in)
	out := render(o, block)
	for i := range in {
		if out[i] != in[i] {
			t.Fatalf("sample %d = %v, want %v", i, out[i], in[i])
		}
	}
}

func TestNewRouteFadesIn(t *testing.T) {
	e := newEngine(t, sona.Config{})
	s := openStream(t, e, "s", mono48)
	o := addOutput(t, e, "out", mono48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, s, constant(block, 1, 1))
	out := render(o, block)
	if out[0] <= 0 || out[0] > 0.01 {
		t.Errorf("first sample = %v, want a small positive value", out[0])
	}
	if out[block-1] != 1 {
		t.Errorf("last sample = %v, want 1", out[block-1])
	}
	for i := 1; i < block; i++ {
		if out[i] < out[i-1] {
			t.Fatalf("fade-in not monotonic at %d: %v < %v", i, out[i], out[i-1])
		}
	}
}

func TestMixesStreams(t *testing.T) {
	e := newEngine(t, sona.Config{})
	o := addOutput(t, e, "out", stereo48)
	a := openStream(t, e, "a", stereo48)
	b := openStream(t, e, "b", stereo48)
	for _, s := range []*sona.Stream{a, b} {
		if err := s.SetOutputs("out"); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, s, constant(block, 2, 0))
	}
	render(o, block)

	mustWrite(t, a, constant(block, 2, 0.25))
	mustWrite(t, b, constant(block, 2, 0.5))
	assertAll(t, render(o, block), 0.75)
}

func TestStreamVolumeAndMute(t *testing.T) {
	e := newEngine(t, sona.Config{})
	s := openStream(t, e, "s", stereo48)
	o := addOutput(t, e, "out", stereo48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}
	settle(t, s, o)

	if err := s.SetVolume(0.5); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, s, constant(block*2, 2, 0.8))
	ramp := render(o, block)
	if ramp[0] <= 0.4 || ramp[len(ramp)-1] != 0.4 {
		t.Errorf("volume ramp went from %v to %v, want (0.4, 0.8] to 0.4", ramp[0], ramp[len(ramp)-1])
	}
	assertAll(t, render(o, block), 0.4)

	s.SetMuted(true)
	mustWrite(t, s, constant(block*2, 2, 0.8))
	render(o, block) // ramp down
	assertAll(t, render(o, block), 0)

	s.SetMuted(false)
	mustWrite(t, s, constant(block*2, 2, 0.8))
	render(o, block) // ramp up
	assertAll(t, render(o, block), 0.4)
}

func TestRouteVolumeIsPerDevice(t *testing.T) {
	e := newEngine(t, sona.Config{})
	s := openStream(t, e, "s", stereo48)
	speakers := addOutput(t, e, "speakers", stereo48)
	headphones := addOutput(t, e, "headphones", stereo48)
	if err := s.SetOutputs("speakers", "headphones"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRouteVolume("headphones", 0.5); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRouteMuted("speakers", true); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, s, constant(block, 2, 0))
	render(speakers, block)
	render(headphones, block)

	mustWrite(t, s, constant(block, 2, 0.6))
	assertAll(t, render(speakers, block), 0)
	assertAll(t, render(headphones, block), 0.3)

	if err := s.SetRouteVolume("elsewhere", 1); !errors.Is(err, sona.ErrNotRouted) {
		t.Errorf("SetRouteVolume on unrouted device: err = %v, want ErrNotRouted", err)
	}
}

func TestChannelConversion(t *testing.T) {
	e := newEngine(t, sona.Config{})
	s := openStream(t, e, "mono", mono48)
	o := addOutput(t, e, "out", stereo48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}
	settle(t, s, o)
	mustWrite(t, s, []float32{0.1, 0.2})
	out := render(o, 2)
	want := []float32{0.1, 0.1, 0.2, 0.2}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("out = %v, want %v", out, want)
		}
	}

	surround := addOutput(t, e, "surround", sona.Format{SampleRate: 48000, Channels: 6})
	st := openStream(t, e, "stereo", stereo48)
	if err := st.SetOutputs(surround.ID()); !errors.Is(err, sona.ErrFormatMismatch) {
		t.Errorf("stereo -> 5.1: err = %v, want ErrFormatMismatch", err)
	}
}

func TestSampleRateConversion(t *testing.T) {
	e := newEngine(t, sona.Config{BufferFrames: 8192})
	s := openStream(t, e, "cd", sona.Format{SampleRate: 44100, Channels: 2})
	o := addOutput(t, e, "out", stereo48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}

	// One second in 100 ms steps: 4410 frames in, 4800 frames out.
	var last []float32
	for i := 0; i < 10; i++ {
		mustWrite(t, s, constant(4410, 2, 0.5))
		last = render(o, 4800)
	}
	assertNear(t, last[len(last)/2:], 0.5, 1e-4)

	// Only the resampler's start-up latency may be missing: the frames
	// rendered must account for all but a few dozen of the frames written.
	if r := routeStats(t, e, s.ID(), "out"); r.UnderrunFrames > 64 || r.OverrunFrames != 0 {
		t.Errorf("underrun %d, overrun %d; want only start-up latency", r.UnderrunFrames, r.OverrunFrames)
	}
}

func TestLiveStreamConfig(t *testing.T) {
	e := newEngine(t, sona.Config{})
	if _, err := e.OpenStream(sona.StreamConfig{Format: mono48, TargetLatency: -time.Millisecond}); !errors.Is(err, sona.ErrInvalidConfig) {
		t.Errorf("negative latency: err = %v, want ErrInvalidConfig", err)
	}
	if _, err := e.OpenStream(sona.StreamConfig{Format: mono48, TargetLatency: 50 * time.Millisecond, BufferFrames: 2048}); !errors.Is(err, sona.ErrInvalidConfig) {
		t.Errorf("buffer smaller than twice the target: err = %v, want ErrInvalidConfig", err)
	}

	// Without an explicit BufferFrames the queue grows to fit the target:
	// 100 ms is 4800 frames, so 9000 queued frames must not overrun.
	s, err := e.OpenStream(sona.StreamConfig{Format: mono48, TargetLatency: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	addOutput(t, e, "out", mono48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, s, constant(9000, 1, 0.1))
	if r := routeStats(t, e, s.ID(), "out"); r.OverrunFrames != 0 {
		t.Errorf("overrun %d frames with an auto-sized buffer", r.OverrunFrames)
	}
}

func TestLiveStreamPrebuffers(t *testing.T) {
	e := newEngine(t, sona.Config{})
	s, err := e.OpenStream(sona.StreamConfig{Name: "mic", Format: mono48, TargetLatency: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	o := addOutput(t, e, "out", mono48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}

	// 10 ms is 480 frames. Below that the route waits silently.
	mustWrite(t, s, constant(256, 1, 0.5))
	assertAll(t, render(o, 256), 0)
	if r := routeStats(t, e, s.ID(), "out"); r.UnderrunFrames != 0 || r.BufferedFrames != 256 {
		t.Fatalf("while prebuffering: %+v, want 256 buffered and no underrun", r)
	}

	mustWrite(t, s, constant(256, 1, 0.5))
	out := render(o, 256)
	if out[255] == 0 {
		t.Fatal("route still silent after reaching its target latency")
	}

	// Starve it: the underrun is counted once, then the route waits for a
	// full target's worth again instead of playing scraps.
	render(o, 512)
	under := routeStats(t, e, s.ID(), "out").UnderrunFrames
	if under == 0 {
		t.Fatal("starving a live route did not count an underrun")
	}
	mustWrite(t, s, constant(100, 1, 0.5))
	assertAll(t, render(o, 256), 0)
	if r := routeStats(t, e, s.ID(), "out"); r.UnderrunFrames != under || r.BufferedFrames != 100 {
		t.Fatalf("while re-prebuffering: %+v, want %d underruns and 100 buffered", r, under)
	}
}

// TestLiveStreamAbsorbsClockDrift drives a live stream from a simulated
// source whose clock runs 200 ppm fast relative to the output, as a capture
// device and a separate playback device typically would. Without drift
// correction the queue would gain 9.6 frames per second and overrun.
func TestLiveStreamAbsorbsClockDrift(t *testing.T) {
	const (
		rate      = 48000
		drift     = 200e-6
		srcBlock  = 480 // source delivers 10 ms blocks
		outBlock  = 256
		simulated = 120 // seconds
		target    = 960 // 20 ms
	)
	e := newEngine(t, sona.Config{})
	s, err := e.OpenStream(sona.StreamConfig{Name: "capture", Format: mono48, TargetLatency: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	o := addOutput(t, e, "out", mono48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}

	src := constant(srcBlock, 1, 0.25)
	out := make([]float32, outBlock)
	delivered := 0
	var underrunAtHalf uint64
	var adjSum float64
	var adjN int
	minBuf, maxBuf := math.MaxInt, 0
	for k := 1; k <= simulated*rate/outBlock; k++ {
		now := float64(k*outBlock) / rate
		for float64(delivered+srcBlock)/(rate*(1+drift)) <= now {
			mustWrite(t, s, src)
			delivered += srcBlock
		}
		o.Render(out)

		if now >= simulated/2 {
			r := routeStats(t, e, s.ID(), "out")
			if underrunAtHalf == 0 {
				underrunAtHalf = r.UnderrunFrames + 1 // +1 so zero is distinguishable
			}
			minBuf = min(minBuf, r.BufferedFrames)
			maxBuf = max(maxBuf, r.BufferedFrames)
			adjSum += r.RateAdjustmentPPM
			adjN++
		}
	}

	// Stats are sampled just after each render has drained a block, so the
	// queue sits about one output block below the level the controller
	// holds at the start of a render.
	r := routeStats(t, e, s.ID(), "out")
	meanAdj := adjSum / float64(adjN)
	t.Logf("second minute: queue %d..%d frames, mean correction %+.1f ppm, overrun %d, underrun %d",
		minBuf, maxBuf, meanAdj, r.OverrunFrames, r.UnderrunFrames)
	if r.OverrunFrames != 0 {
		t.Errorf("overran %d frames", r.OverrunFrames)
	}
	if r.UnderrunFrames+1 != underrunAtHalf {
		t.Errorf("underruns grew from %d to %d in the second minute", underrunAtHalf-1, r.UnderrunFrames)
	}
	if lo, hi := target-outBlock-srcBlock, target-outBlock+srcBlock; minBuf < lo || maxBuf > hi {
		t.Errorf("queue ranged %d..%d frames, want within %d..%d", minBuf, maxBuf, lo, hi)
	}
	if math.Abs(meanAdj-drift*1e6) > 10 {
		t.Errorf("mean correction %.1f ppm, want within 10 of %.0f", meanAdj, drift*1e6)
	}
	assertNear(t, out, 0.25, 1e-3) // still clean, steady output
}

func assertNear(t testing.TB, got []float32, want, tol float64) {
	t.Helper()
	for i, v := range got {
		if math.Abs(float64(v)-want) > tol {
			t.Fatalf("sample %d = %v, want %v ±%v", i, v, want, tol)
		}
	}
}

func TestSetOutputsIsAtomic(t *testing.T) {
	e := newEngine(t, sona.Config{})
	addOutput(t, e, "a", stereo48)
	addOutput(t, e, "surround", sona.Format{SampleRate: 48000, Channels: 6})
	s := openStream(t, e, "s", stereo48)
	if err := s.SetOutputs("a"); err != nil {
		t.Fatal(err)
	}

	if err := s.SetOutputs("a", "surround"); !errors.Is(err, sona.ErrFormatMismatch) {
		t.Errorf("unsupported channel conversion: err = %v, want ErrFormatMismatch", err)
	}
	if err := s.SetOutputs("missing"); !errors.Is(err, sona.ErrUnknownDevice) {
		t.Errorf("unknown device: err = %v, want ErrUnknownDevice", err)
	}
	if got := s.Outputs(); len(got) != 1 || got[0] != "a" {
		t.Errorf("Outputs after failed calls = %v, want [a]", got)
	}

	if err := s.SetOutputs("a", "a"); err != nil {
		t.Fatal(err)
	}
	if got := s.Outputs(); len(got) != 1 {
		t.Errorf("duplicate IDs not collapsed: %v", got)
	}
}

func TestOverrunAndUnderrunAreCounted(t *testing.T) {
	e := newEngine(t, sona.Config{BufferFrames: 64})
	s := openStream(t, e, "s", mono48)
	o := addOutput(t, e, "out", mono48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}

	render(o, 32) // before the producer starts: not an underrun
	if r := routeStats(t, e, s.ID(), "out"); r.UnderrunFrames != 0 {
		t.Errorf("underrun before first write = %d, want 0", r.UnderrunFrames)
	}

	mustWrite(t, s, constant(100, 1, 0.1))
	r := routeStats(t, e, s.ID(), "out")
	if r.OverrunFrames != 36 || r.BufferedFrames != 64 {
		t.Errorf("after overfilling: overrun %d buffered %d, want 36 and 64", r.OverrunFrames, r.BufferedFrames)
	}

	render(o, 128)
	if r := routeStats(t, e, s.ID(), "out"); r.UnderrunFrames != 64 || r.BufferedFrames != 0 {
		t.Errorf("after draining: underrun %d buffered %d, want 64 and 0", r.UnderrunFrames, r.BufferedFrames)
	}
}

func TestMixIsClampedAndClippingCounted(t *testing.T) {
	e := newEngine(t, sona.Config{})
	o := addOutput(t, e, "out", mono48)
	var streams []*sona.Stream
	for i := 0; i < 2; i++ {
		s := openStream(t, e, "loud", mono48)
		if err := s.SetOutputs("out"); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, s, constant(block, 1, 0))
		streams = append(streams, s)
	}
	render(o, block)
	for _, s := range streams {
		mustWrite(t, s, constant(10, 1, 0.75))
	}
	assertAll(t, render(o, 10), 1)
	if got := e.Stats().Devices[0].ClippedSamples; got != 10 {
		t.Errorf("ClippedSamples = %d, want 10", got)
	}
}

func TestRouteSurvivesDeviceReconnect(t *testing.T) {
	e := newEngine(t, sona.Config{})
	s := openStream(t, e, "s", stereo48)
	o := addOutput(t, e, "bt", stereo48)
	if err := s.SetOutputs("bt"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRouteVolume("bt", 0.5); err != nil {
		t.Fatal(err)
	}

	if err := o.Close(); err != nil {
		t.Fatal(err)
	}
	if r := routeStats(t, e, s.ID(), "bt"); r.Connected {
		t.Fatal("route still connected after device removal")
	}
	mustWrite(t, s, constant(block, 2, 0.5)) // goes nowhere, must not count as overrun
	assertAll(t, render(o, block), 0)
	if err := s.SetRouteVolume("bt", 0.25); err != nil {
		t.Errorf("SetRouteVolume while disconnected: %v", err)
	}

	o2 := addOutput(t, e, "bt", stereo48)
	r := routeStats(t, e, s.ID(), "bt")
	if !r.Connected || r.Volume != 0.25 || r.OverrunFrames != 0 {
		t.Fatalf("after reconnect: %+v, want connected at volume 0.25 with no overruns", r)
	}
	settle(t, s, o2)
	mustWrite(t, s, constant(block, 2, 0.8))
	assertAll(t, render(o2, block), 0.2)
}

func TestOutputRouted(t *testing.T) {
	e := newEngine(t, sona.Config{})
	o := addOutput(t, e, "spk", stereo48)
	a := openStream(t, e, "a", stereo48)
	b := openStream(t, e, "b", stereo48)
	devRoutes := func() int {
		for _, d := range e.Stats().Devices {
			if d.ID == "spk" {
				return d.Routes
			}
		}
		t.Fatal("output missing from stats")
		return 0
	}
	if o.Routed() || devRoutes() != 0 {
		t.Fatal("new output reports routes")
	}
	if err := a.SetOutputs("spk"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetOutputs("spk"); err != nil {
		t.Fatal(err)
	}
	if !o.Routed() || devRoutes() != 2 {
		t.Fatalf("Routed %v with %d routes, want true with 2", o.Routed(), devRoutes())
	}
	a.Close()
	if err := b.SetOutputs(); err != nil {
		t.Fatal(err)
	}
	if o.Routed() || devRoutes() != 0 {
		t.Fatal("output still reports routes after they were removed")
	}
}

func TestReconnectWithIncompatibleFormatStaysDisconnected(t *testing.T) {
	e := newEngine(t, sona.Config{})
	s := openStream(t, e, "s", stereo48)
	o := addOutput(t, e, "dev", stereo48)
	if err := s.SetOutputs("dev"); err != nil {
		t.Fatal(err)
	}
	o.Close()
	o = addOutput(t, e, "dev", sona.Format{SampleRate: 48000, Channels: 6})
	if routeStats(t, e, s.ID(), "dev").Connected {
		t.Fatal("route connected to a device with an unsupported channel layout")
	}
	o.Close()
	addOutput(t, e, "dev", stereo48)
	if !routeStats(t, e, s.ID(), "dev").Connected {
		t.Fatal("route not restored when the compatible device returned")
	}
}

func TestEvents(t *testing.T) {
	e := newEngine(t, sona.Config{})
	events, cancel := e.Subscribe(16)

	o := addOutput(t, e, "out", stereo48)
	s := openStream(t, e, "s", stereo48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}
	o.Close()
	s.Close()

	want := []sona.Event{
		{Kind: sona.EventDeviceAdded, Device: "out"},
		{Kind: sona.EventStreamOpened, Stream: s.ID()},
		{Kind: sona.EventRoutesChanged, Stream: s.ID()},
		{Kind: sona.EventRoutesChanged, Stream: s.ID(), Device: "out"},
		{Kind: sona.EventDeviceRemoved, Device: "out"},
		{Kind: sona.EventStreamClosed, Stream: s.ID()},
	}
	for i, w := range want {
		select {
		case got := <-events:
			if got != w {
				t.Fatalf("event %d = %+v (%v), want %+v (%v)", i, got, got.Kind, w, w.Kind)
			}
		case <-time.After(time.Second):
			t.Fatalf("event %d not delivered", i)
		}
	}

	cancel()
	if _, ok := <-events; ok {
		t.Fatal("channel open after cancel")
	}
	cancel() // idempotent

	events2, _ := e.Subscribe(1)
	e.Close()
	if _, ok := <-events2; ok {
		t.Fatal("channel open after engine close")
	}
}

func TestSlowSubscriberDropsEvents(t *testing.T) {
	e := newEngine(t, sona.Config{})
	_, cancel := e.Subscribe(1)
	defer cancel()
	openStream(t, e, "a", stereo48)
	openStream(t, e, "b", stereo48)
	if got := e.Stats().EventsDropped; got != 1 {
		t.Fatalf("EventsDropped = %d, want 1", got)
	}
}

func TestClose(t *testing.T) {
	e := newEngine(t, sona.Config{})
	s := openStream(t, e, "s", stereo48)
	o := addOutput(t, e, "out", stereo48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, s, constant(block, 2, 0.5))

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if err := s.Write(constant(block, 2, 0.5)); !errors.Is(err, sona.ErrClosed) {
		t.Errorf("Write after Close: err = %v, want ErrClosed", err)
	}
	assertAll(t, render(o, block), 0) // queued audio discarded
	if len(e.Stats().Streams) != 0 {
		t.Error("closed stream still reported in Stats")
	}

	e.Close()
	if _, err := e.OpenStream(sona.StreamConfig{Format: stereo48}); !errors.Is(err, sona.ErrClosed) {
		t.Errorf("OpenStream after engine Close: err = %v, want ErrClosed", err)
	}
	if _, err := e.AddOutput(sona.OutputConfig{ID: "x", Format: stereo48}); !errors.Is(err, sona.ErrClosed) {
		t.Errorf("AddOutput after engine Close: err = %v, want ErrClosed", err)
	}
	buf := constant(block, 2, 9)
	o.Render(buf)
	assertAll(t, buf, 0)
}

func TestWriteInt16(t *testing.T) {
	e := newEngine(t, sona.Config{BufferFrames: 4096})
	s := openStream(t, e, "s", mono48)
	o := addOutput(t, e, "out", mono48)
	if err := s.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}
	settle(t, s, o)

	// Larger than the internal conversion chunk, to cover chunking.
	in := make([]int16, 3000)
	for i := range in {
		in[i] = int16(i*7 - 10000)
	}
	if err := s.WriteInt16(in); err != nil {
		t.Fatal(err)
	}
	out := render(o, len(in))
	for i, v := range in {
		if want := float32(v) / 32768; out[i] != want {
			t.Fatalf("sample %d = %v, want %v", i, out[i], want)
		}
	}
}

func TestRealtimePathsDoNotAllocate(t *testing.T) {
	e := newEngine(t, sona.Config{})
	o := addOutput(t, e, "out", stereo48)
	var streams []*sona.Stream
	for i := 0; i < 4; i++ {
		s := openStream(t, e, "s", stereo48)
		if err := s.SetOutputs("out"); err != nil {
			t.Fatal(err)
		}
		streams = append(streams, s)
	}
	// Include a resampled route.
	cd := openStream(t, e, "cd", sona.Format{SampleRate: 44100, Channels: 2})
	if err := cd.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}
	streams = append(streams, cd)
	// And a live route, which adds drift correction.
	live, err := e.OpenStream(sona.StreamConfig{Format: stereo48, TargetLatency: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := live.SetOutputs("out"); err != nil {
		t.Fatal(err)
	}
	streams = append(streams, live)
	in := constant(block, 2, 0.1)
	in16 := make([]int16, block*2)
	out := make([]float32, block*2)

	allocs := testing.AllocsPerRun(200, func() {
		for _, s := range streams {
			_ = s.Write(in)
		}
		o.Render(out)
	})
	if allocs != 0 {
		t.Errorf("Write+Render allocated %.1f times per block", allocs)
	}
	if allocs := testing.AllocsPerRun(200, func() { _ = streams[0].WriteInt16(in16); o.Render(out) }); allocs != 0 {
		t.Errorf("WriteInt16+Render allocated %.1f times per block", allocs)
	}
}

// TestConcurrentUse exercises producers, a render loop and control-plane
// changes at the same time. Its value is in running under -race.
func TestConcurrentUse(t *testing.T) {
	e := newEngine(t, sona.Config{})
	a := addOutput(t, e, "a", stereo48)
	addOutput(t, e, "b", stereo48)
	s1 := openStream(t, e, "s1", stereo48)
	s2 := openStream(t, e, "s2", mono48)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	loop := func(f func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					f()
				}
			}
		}()
	}

	in2, in1 := constant(block, 2, 0.1), constant(block, 1, 0.1)
	loop(func() { _ = s1.Write(in2) })
	loop(func() { _ = s1.Write(in2) }) // second producer on the same stream
	loop(func() { _ = s2.Write(in1) })
	outA := make([]float32, block*2)
	loop(func() { a.Render(outA) })
	i := 0
	loop(func() {
		i++
		switch i % 5 {
		case 0:
			_ = s1.SetOutputs("a", "b")
		case 1:
			_ = s2.SetOutputs("a")
		case 2:
			_ = s1.SetVolume(float32(i%3) / 2)
			s2.SetMuted(i%2 == 0)
		case 3:
			_ = s1.SetOutputs("b")
		case 4:
			_ = e.Stats()
		}
	})
	loop(func() {
		// Unplug and replug a device the render loop isn't driving.
		if b, err := e.AddOutput(sona.OutputConfig{ID: "b", Format: stereo48}); err == nil {
			b.Render(make([]float32, 64))
			b.Close()
		}
	})

	time.Sleep(200 * time.Millisecond)
	close(stop)
	wg.Wait()
}

func BenchmarkRender(b *testing.B) {
	kinds := []struct {
		name string
		cfg  sona.StreamConfig
	}{
		{"direct", sona.StreamConfig{Format: stereo48}},
		{"resampled", sona.StreamConfig{Format: sona.Format{SampleRate: 44100, Channels: 2}}},
		{"live", sona.StreamConfig{Format: stereo48, TargetLatency: time.Millisecond}},
	}
	for _, kind := range kinds {
		for _, n := range []int{1, 8, 32} {
			b.Run(kind.name+"/"+strconv.Itoa(n)+"streams", func(b *testing.B) {
				e := newEngine(b, sona.Config{})
				o := addOutput(b, e, "out", stereo48)
				var streams []*sona.Stream
				for i := 0; i < n; i++ {
					s, err := e.OpenStream(kind.cfg)
					if err != nil {
						b.Fatal(err)
					}
					if err := s.SetOutputs("out"); err != nil {
						b.Fatal(err)
					}
					streams = append(streams, s)
				}
				// Enough input per block for any of the route kinds.
				in := constant(block+64, 2, 0.01)
				out := make([]float32, block*2)
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					for _, s := range streams {
						_ = s.Write(in)
					}
					b.StartTimer()
					o.Render(out)
				}
			})
		}
	}
}

func BenchmarkWriteTwoRoutes(b *testing.B) {
	e := newEngine(b, sona.Config{})
	a := addOutput(b, e, "a", stereo48)
	c := addOutput(b, e, "c", stereo48)
	s := openStream(b, e, "s", stereo48)
	if err := s.SetOutputs("a", "c"); err != nil {
		b.Fatal(err)
	}
	in := constant(block, 2, 0.01)
	out := make([]float32, block*2)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = s.Write(in)
		b.StopTimer()
		a.Render(out)
		c.Render(out)
		b.StartTimer()
	}
}
