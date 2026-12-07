package dsp

import (
	"math"
	"testing"
)

// resampleSine converts a sine at freq Hz from inRate to outRate through the
// pull interface in blocks of block output frames and returns the output.
func resampleSine(t testing.TB, inRate, outRate, freq, amp float64, channels, outFrames, block int) []float32 {
	t.Helper()
	rs := NewResampler(channels, inRate/outRate, block)
	out := make([]float32, 0, outFrames*channels)
	dst := make([]float32, block*channels)
	n := 0 // input frame counter
	for len(out) < outFrames*channels {
		in := rs.Input(rs.Need(block))
		for f := 0; f < len(in)/channels; f++ {
			v := float32(amp * math.Sin(2*math.Pi*freq*float64(n)/inRate))
			for c := 0; c < channels; c++ {
				in[f*channels+c] = v
			}
			n++
		}
		rs.Commit(len(in) / channels)
		got := rs.Process(dst, block)
		if got != block {
			t.Fatalf("Process produced %d frames after Need was satisfied, want %d", got, block)
		}
		out = append(out, dst[:got*channels]...)
	}
	return out[:outFrames*channels]
}

// fitSine finds the best-fitting sine at freq in channel 0 of x and returns
// its amplitude and the residual (noise + distortion) relative to it in dB.
func fitSine(x []float32, channels int, freq, rate float64) (amp, residualDB float64) {
	var ss, sc, cc, ys, yc float64
	n := len(x) / channels
	for i := 0; i < n; i++ {
		s := math.Sin(2 * math.Pi * freq * float64(i) / rate)
		c := math.Cos(2 * math.Pi * freq * float64(i) / rate)
		y := float64(x[i*channels])
		ss += s * s
		sc += s * c
		cc += c * c
		ys += y * s
		yc += y * c
	}
	det := ss*cc - sc*sc
	a := (ys*cc - yc*sc) / det
	b := (yc*ss - ys*sc) / det
	var res, sig float64
	for i := 0; i < n; i++ {
		s := math.Sin(2 * math.Pi * freq * float64(i) / rate)
		c := math.Cos(2 * math.Pi * freq * float64(i) / rate)
		fit := a*s + b*c
		d := float64(x[i*channels]) - fit
		res += d * d
		sig += fit * fit
	}
	return math.Hypot(a, b), 10 * math.Log10(res/sig)
}

func rms(x []float32) float64 {
	var s float64
	for _, v := range x {
		s += float64(v) * float64(v)
	}
	return math.Sqrt(s / float64(len(x)))
}

func TestResamplerSineAccuracy(t *testing.T) {
	for _, tc := range []struct {
		in, out, freq float64
	}{
		{44100, 48000, 1000},
		{48000, 44100, 1000},
		{48000, 48000, 1000},
		{16000, 48000, 440},
		{96000, 48000, 5000},
		{44100, 48000, 15000},
	} {
		out := resampleSine(t, tc.in, tc.out, tc.freq, 0.5, 2, 48000, 256)
		// Skip the filter's start-up transient.
		amp, resDB := fitSine(out[2*256:], 2, tc.freq, tc.out)
		t.Logf("%v -> %v Hz, %v Hz tone: amplitude %.5f, residual %.1f dB", tc.in, tc.out, tc.freq, amp, resDB)
		if math.Abs(amp-0.5) > 0.5*0.012 { // within 0.1 dB
			t.Errorf("%v -> %v Hz: amplitude %.5f, want 0.5 ±0.1 dB", tc.in, tc.out, amp)
		}
		if resDB > -70 {
			t.Errorf("%v -> %v Hz: residual %.1f dB, want below -70 dB", tc.in, tc.out, resDB)
		}
	}
}

func TestResamplerRejectsContentAboveOutputNyquist(t *testing.T) {
	// 23 kHz is representable at 48 kHz but not at 44.1 kHz, where it would
	// alias to 21.1 kHz.
	out := resampleSine(t, 48000, 44100, 23000, 0.5, 1, 44100, 256)
	db := 20 * math.Log10(rms(out[1024:])/(0.5/math.Sqrt2))
	t.Logf("23 kHz at 48 -> 44.1 kHz: %.1f dB", db)
	if db > -60 {
		t.Errorf("aliased energy %.1f dB, want below -60 dB", db)
	}
}

func TestResamplerPassesDC(t *testing.T) {
	rs := NewResampler(1, 44100.0/48000, 100)
	dst := make([]float32, 100)
	for i := 0; i < 20; i++ {
		in := rs.Input(rs.Need(100))
		for j := range in {
			in[j] = 0.25
		}
		rs.Commit(len(in))
		rs.Process(dst, 100)
	}
	for i, v := range dst {
		if math.Abs(float64(v)-0.25) > 1e-5 {
			t.Fatalf("sample %d = %v, want 0.25", i, v)
		}
	}
}

func TestResamplerStarvedProducesPartialOutput(t *testing.T) {
	rs := NewResampler(1, 1, 64)
	dst := make([]float32, 64)
	if n := rs.Process(dst, 64); n != 0 {
		t.Fatalf("Process with no input produced %d frames", n)
	}
	// The filter needs resampleHalfTaps frames of lookahead before its
	// first output, so 40 frames yield only a few outputs.
	in := rs.Input(40)
	rs.Commit(len(in))
	n := rs.Process(dst, 64)
	if n != 40-resampleHalfTaps+1 {
		t.Fatalf("Process with 40 input frames produced %d frames, want %d", n, 40-resampleHalfTaps+1)
	}
	// What remains to produce the rest must be exactly what Need reports.
	in = rs.Input(rs.Need(64 - n))
	rs.Commit(len(in))
	if m := rs.Process(dst, 64-n); m != 64-n {
		t.Fatalf("after satisfying Need, produced %d of %d frames", m, 64-n)
	}
}

func TestResamplerRatioIsClamped(t *testing.T) {
	rs := NewResampler(1, 2, 16)
	rs.SetRatio(3)
	if want := 2 * (1 + MaxRatioDeviation); rs.Ratio() != want {
		t.Errorf("Ratio = %v, want %v", rs.Ratio(), want)
	}
	rs.SetRatio(0)
	if want := 2 * (1 - MaxRatioDeviation); rs.Ratio() != want {
		t.Errorf("Ratio = %v, want %v", rs.Ratio(), want)
	}
}

// TestResamplerRatioChangeIsSmooth checks that nudging the ratio, as drift
// correction does, produces no discontinuity.
func TestResamplerRatioChangeIsSmooth(t *testing.T) {
	const rate = 48000.0
	rs := NewResampler(1, 1, 256)
	dst := make([]float32, 256)
	var out []float32
	n := 0
	for b := 0; b < 200; b++ {
		rs.SetRatio(1 + 0.002*math.Sin(float64(b)/5)) // swing ±2000 ppm
		in := rs.Input(rs.Need(256))
		for i := range in {
			in[i] = float32(0.5 * math.Sin(2*math.Pi*1000*float64(n)/rate))
			n++
		}
		rs.Commit(len(in))
		rs.Process(dst, 256)
		out = append(out, dst...)
	}
	// A 1 kHz sine at 0.5 changes by at most 2π·1000/48000·0.5 ≈ 0.066 per
	// sample. A splice or skipped frame would exceed that.
	for i := 512; i < len(out); i++ {
		if d := math.Abs(float64(out[i] - out[i-1])); d > 0.07 {
			t.Fatalf("jump of %.3f at sample %d", d, i)
		}
	}
}

func TestResamplerDoesNotAllocate(t *testing.T) {
	rs := NewResampler(2, 44100.0/48000, 256)
	dst := make([]float32, 512)
	allocs := testing.AllocsPerRun(100, func() {
		in := rs.Input(rs.Need(256))
		rs.Commit(len(in) / 2)
		rs.Process(dst, 256)
	})
	if allocs != 0 {
		t.Fatalf("resampler allocated %.1f times per block", allocs)
	}
}

func BenchmarkResampler256Stereo(b *testing.B) {
	rs := NewResampler(2, 44100.0/48000, 256)
	dst := make([]float32, 512)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		in := rs.Input(rs.Need(256))
		rs.Commit(len(in) / 2)
		rs.Process(dst, 256)
	}
}
