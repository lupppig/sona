package sona_test

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/lupppig/sona"
)

// These tests load the engine harder and longer than the unit tests, and
// check its results rather than only that it survives. They use synthetic
// audio and run in a few seconds, also under the race detector.

// TestManyStreamsSustained plays 64 streams to four outputs for 5 seconds
// of audio, in lockstep as a paced producer and a device would, and checks
// every rendered sample against the expected mix.
func TestManyStreamsSustained(t *testing.T) {
	const (
		streams = 64
		outputs = 4
		seconds = 5
	)
	e := newEngine(t, sona.Config{})
	outs := make([]*sona.Output, outputs)
	for i := range outs {
		outs[i] = addOutput(t, e, sona.DeviceID(fmt.Sprintf("o%d", i)), stereo48)
	}
	// Stream k plays the constant (k+1)/8192 on outputs k and k+1 (mod 4),
	// so each output mixes 32 streams and no sum clips.
	var want [outputs]float32
	ss := make([]*sona.Stream, streams)
	in := make([][]float32, streams)
	for k := range ss {
		ss[k] = openStream(t, e, fmt.Sprintf("s%d", k), stereo48)
		a, b := k%outputs, (k+1)%outputs
		if err := ss[k].SetOutputs(outs[a].ID(), outs[b].ID()); err != nil {
			t.Fatal(err)
		}
		v := float32(k+1) / 8192
		in[k] = constant(block, 2, v)
		want[a] += v
		want[b] += v
	}

	buf := make([]float32, block*2)
	blocks := seconds * 48000 / block
	for i := range blocks {
		for k, s := range ss {
			mustWrite(t, s, in[k])
		}
		for o, out := range outs {
			out.Render(buf)
			if i == 0 {
				continue // the new routes fade in during the first block
			}
			for j, v := range buf {
				if math.Abs(float64(v-want[o])) > 1e-5 {
					t.Fatalf("block %d, output %d, sample %d: got %v, want %v", i, o, j, v, want[o])
				}
			}
		}
	}

	st := e.Stats()
	for _, d := range st.Devices {
		if d.FramesRendered != uint64(blocks*block) || d.ClippedSamples != 0 {
			t.Errorf("output %s: %d frames rendered, %d clipped; want %d and 0", d.ID, d.FramesRendered, d.ClippedSamples, blocks*block)
		}
	}
	for _, s := range st.Streams {
		for _, r := range s.Routes {
			if r.OverrunFrames != 0 || r.UnderrunFrames != 0 || r.BufferedFrames != 0 {
				t.Errorf("stream %s to %s: %d overrun, %d underrun, %d buffered frames; want 0",
					s.Name, r.Device, r.OverrunFrames, r.UnderrunFrames, r.BufferedFrames)
			}
		}
	}
}

// TestStreamChurn has workers open, route, play and close streams of
// several formats, some live, while outputs render, one output is
// repeatedly unplugged and replugged, and stats and events are read. When
// the workers are done, nothing may be left behind and the engine must
// still work.
func TestStreamChurn(t *testing.T) {
	e := newEngine(t, sona.Config{})
	fixed := []sona.DeviceID{"a", "b", "c"}
	outs := make([]*sona.Output, len(fixed))
	for i, id := range fixed {
		outs[i] = addOutput(t, e, id, stereo48)
	}
	all := append(fixed, "hotplug")
	events, unsubscribe := e.Subscribe(4096)
	defer unsubscribe()

	stop := make(chan struct{})
	var background sync.WaitGroup
	run := func(f func()) {
		background.Add(1)
		go func() {
			defer background.Done()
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
	for _, o := range outs {
		buf := make([]float32, block*2)
		run(func() { o.Render(buf) })
	}
	hotBuf := make([]float32, 64*2)
	run(func() {
		o, err := e.AddOutput(sona.OutputConfig{ID: "hotplug", Format: stereo48})
		if err != nil {
			t.Error(err)
			return
		}
		for range 10 {
			o.Render(hotBuf)
		}
		o.Close()
	})
	run(func() { _ = e.Stats() })
	opened, closed := 0, 0
	background.Add(1)
	go func() {
		defer background.Done()
		for ev := range events {
			switch ev.Kind {
			case sona.EventStreamOpened:
				opened++
			case sona.EventStreamClosed:
				closed++
			}
		}
	}()

	formats := []sona.Format{stereo48, mono48, {SampleRate: 44100, Channels: 2}, {SampleRate: 96000, Channels: 1}}
	const workers, rounds = 8, 40
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(w), 1))
			for r := range rounds {
				f := formats[rng.IntN(len(formats))]
				cfg := sona.StreamConfig{Name: fmt.Sprintf("w%d-%d", w, r), Format: f}
				if rng.IntN(3) == 0 {
					cfg.TargetLatency = 20 * time.Millisecond
				}
				s, err := e.OpenStream(cfg)
				if err != nil {
					t.Error(err)
					return
				}
				in := constant(block, f.Channels, 0.01)
				for step := range 20 {
					switch rng.IntN(6) {
					case 0:
						var ids []sona.DeviceID
						for _, id := range all {
							if rng.IntN(2) == 0 {
								ids = append(ids, id)
							}
						}
						// The hot-plugged output may be absent, which
						// SetOutputs refuses.
						if err := s.SetOutputs(ids...); err != nil && !errors.Is(err, sona.ErrUnknownDevice) {
							t.Errorf("SetOutputs(%v): %v", ids, err)
						}
					case 1:
						if err := s.SetVolume(rng.Float32()); err != nil {
							t.Error(err)
						}
					case 2:
						if outputs := s.Outputs(); len(outputs) > 0 {
							id := outputs[rng.IntN(len(outputs))]
							if err := s.SetRouteVolume(id, rng.Float32()); err != nil {
								t.Errorf("SetRouteVolume(%s) at step %d: %v", id, step, err)
							}
							if err := s.SetRouteMuted(id, rng.IntN(2) == 0); err != nil {
								t.Error(err)
							}
						}
					default:
						if err := s.Write(in); err != nil {
							t.Error(err)
						}
					}
				}
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	close(stop)
	unsubscribe()
	background.Wait()

	st := e.Stats()
	if len(st.Streams) != 0 {
		t.Errorf("%d streams left after all were closed", len(st.Streams))
	}
	for i, o := range outs {
		if o.Routed() {
			t.Errorf("output %s still has routes", fixed[i])
		}
		if out := render(o, block); !isSilent(out) {
			t.Errorf("output %s not silent after all streams closed", fixed[i])
		}
	}
	if st.EventsDropped == 0 && (opened != workers*rounds || closed != workers*rounds) {
		t.Errorf("events: %d streams opened and %d closed, want %d each", opened, closed, workers*rounds)
	}

	// The engine still routes and mixes.
	s := openStream(t, e, "after", stereo48)
	if err := s.SetOutputs("a"); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, s, constant(block, 2, 0.5))
	mustWrite(t, s, constant(block, 2, 0.5))
	render(outs[0], block)
	if out := render(outs[0], block); out[0] != 0.5 || out[len(out)-1] != 0.5 {
		t.Errorf("after churn, output plays %v...%v, want 0.5", out[0], out[len(out)-1])
	}
}

// TestCloseUnderLoad closes the engine while producers write and outputs
// render, then checks the documented behaviour after Close.
func TestCloseUnderLoad(t *testing.T) {
	e, err := sona.New(sona.Config{})
	if err != nil {
		t.Fatal(err)
	}
	var outs []*sona.Output
	for _, id := range []sona.DeviceID{"a", "b"} {
		outs = append(outs, addOutput(t, e, id, stereo48))
	}
	var streams []*sona.Stream
	for i := range 8 {
		s := openStream(t, e, fmt.Sprint(i), stereo48)
		if err := s.SetOutputs("a", "b"); err != nil {
			t.Fatal(err)
		}
		streams = append(streams, s)
	}
	events, _ := e.Subscribe(1)

	var wg sync.WaitGroup
	writeErrs := make([]error, len(streams))
	for i, s := range streams {
		wg.Add(1)
		go func() {
			defer wg.Done()
			in := constant(block, 2, 0.01)
			for {
				if err := s.Write(in); err != nil {
					writeErrs[i] = err
					return
				}
			}
		}()
	}
	done := make(chan struct{})
	for _, o := range outs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]float32, block*2)
			for {
				select {
				case <-done:
					return
				default:
					o.Render(buf)
				}
			}
		}()
	}

	time.Sleep(50 * time.Millisecond)
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	close(done)
	wg.Wait()

	for i, err := range writeErrs {
		if !errors.Is(err, sona.ErrClosed) {
			t.Errorf("stream %d: write after Close returned %v, want ErrClosed", i, err)
		}
	}
	for _, o := range outs {
		if out := render(o, block); !isSilent(out) {
			t.Errorf("output %s renders audio after Close", o.ID())
		}
	}
	if st := e.Stats(); len(st.Streams) != 0 || len(st.Devices) != 0 {
		t.Errorf("after Close: %d streams, %d devices", len(st.Streams), len(st.Devices))
	}
	for range events {
		// Drain until the subscription is closed; a hang here fails the test.
	}
	if err := e.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func isSilent(b []float32) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}
