package dsp

import (
	"math"
	"testing"
)

func approx(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-6 }

func TestMixIntoConstantGainAccumulates(t *testing.T) {
	dst := []float32{0.1, 0.1, 0.1, 0.1}
	src := []float32{0.5, -0.5, 0.25, -0.25}
	MixInto(dst, 2, src, 2, 2, 0.5, 0.5)
	want := []float32{0.35, -0.15, 0.225, -0.025}
	for i := range want {
		if !approx(dst[i], want[i]) {
			t.Fatalf("dst = %v, want %v", dst, want)
		}
	}
}

func TestMixIntoRampReachesTargetOnLastFrame(t *testing.T) {
	dst := make([]float32, 4)
	src := []float32{1, 1, 1, 1}
	MixInto(dst, 1, src, 1, 4, 0, 1)
	want := []float32{0.25, 0.5, 0.75, 1}
	for i := range want {
		if !approx(dst[i], want[i]) {
			t.Fatalf("ramp = %v, want %v", dst, want)
		}
	}
}

func TestMixIntoMonoToStereo(t *testing.T) {
	dst := make([]float32, 4)
	MixInto(dst, 2, []float32{0.2, -0.4}, 1, 2, 1, 1)
	want := []float32{0.2, 0.2, -0.4, -0.4}
	for i := range want {
		if !approx(dst[i], want[i]) {
			t.Fatalf("dst = %v, want %v", dst, want)
		}
	}
}

func TestMixIntoStereoToMonoAverages(t *testing.T) {
	dst := make([]float32, 2)
	MixInto(dst, 1, []float32{0.2, 0.4, 1, -1}, 2, 2, 1, 1)
	if !approx(dst[0], 0.3) || !approx(dst[1], 0) {
		t.Fatalf("dst = %v, want [0.3 0]", dst)
	}
}

func TestMixIntoSilentGainLeavesDestination(t *testing.T) {
	dst := []float32{0.3, 0.3}
	MixInto(dst, 1, []float32{1, 1}, 1, 2, 0, 0)
	if dst[0] != 0.3 || dst[1] != 0.3 {
		t.Fatalf("dst = %v, want unchanged", dst)
	}
}

func TestCanConvertChannels(t *testing.T) {
	for _, tc := range []struct {
		src, dst int
		ok       bool
	}{{2, 2, true}, {1, 6, true}, {6, 1, true}, {2, 6, false}, {6, 2, false}} {
		if got := CanConvertChannels(tc.src, tc.dst); got != tc.ok {
			t.Errorf("CanConvertChannels(%d, %d) = %v, want %v", tc.src, tc.dst, got, tc.ok)
		}
	}
}

func TestClamp(t *testing.T) {
	buf := []float32{0.5, 1.5, -2, float32(math.NaN()), -1, 1}
	if n := Clamp(buf); n != 3 {
		t.Fatalf("Clamp counted %d, want 3", n)
	}
	want := []float32{0.5, 1, -1, 0, -1, 1}
	for i := range want {
		if buf[i] != want[i] {
			t.Fatalf("buf = %v, want %v", buf, want)
		}
	}
}

func TestInt16ToFloat32(t *testing.T) {
	dst := make([]float32, 3)
	Int16ToFloat32(dst, []int16{-32768, 0, 16384})
	if dst[0] != -1 || dst[1] != 0 || dst[2] != 0.5 {
		t.Fatalf("dst = %v", dst)
	}
}

func TestMixIntoDoesNotAllocate(t *testing.T) {
	dst := make([]float32, 512)
	src := make([]float32, 512)
	if a := testing.AllocsPerRun(100, func() { MixInto(dst, 2, src, 2, 256, 0.5, 1) }); a != 0 {
		t.Fatalf("MixInto allocated %.1f times", a)
	}
}

func BenchmarkMixInto256Stereo(b *testing.B) {
	dst := make([]float32, 512)
	src := make([]float32, 512)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		MixInto(dst, 2, src, 2, 256, 0.5, 0.8)
	}
}

func BenchmarkClamp256Stereo(b *testing.B) {
	buf := make([]float32, 512)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		Clamp(buf)
	}
}
