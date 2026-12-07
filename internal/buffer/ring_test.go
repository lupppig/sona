package buffer

import (
	"sync"
	"testing"
)

func TestNewRingRoundsUpToPowerOfTwo(t *testing.T) {
	for _, tc := range []struct{ in, want int }{{1, 1}, {3, 4}, {4, 4}, {1000, 1024}} {
		if got := NewRing(tc.in, 2).Capacity(); got != tc.want {
			t.Errorf("NewRing(%d).Capacity() = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestRingPartialWriteWhenFull(t *testing.T) {
	r := NewRing(4, 2)
	src := []float32{1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6}
	if n := r.Write(src); n != 4 {
		t.Fatalf("Write accepted %d frames, want 4", n)
	}
	if n := r.Write(src); n != 0 {
		t.Fatalf("Write into full ring accepted %d frames, want 0", n)
	}
	if r.Len() != 4 || r.Free() != 0 {
		t.Fatalf("Len/Free = %d/%d, want 4/0", r.Len(), r.Free())
	}
}

func TestRingReadPreservesOrderAcrossWrap(t *testing.T) {
	r := NewRing(4, 1)
	dst := make([]float32, 3)
	next := float32(0)
	want := float32(0)

	// Interleave writes and reads of different sizes so the indices wrap
	// many times at different offsets.
	for round := 0; round < 50; round++ {
		src := make([]float32, round%4+1)
		for i := range src {
			src[i] = next + float32(i)
		}
		next += float32(r.Write(src))

		n := r.Read(dst[:round%3+1])
		for i := 0; i < n; i++ {
			if dst[i] != want {
				t.Fatalf("round %d: read %v, want %v", round, dst[i], want)
			}
			want++
		}
	}
}

func TestRingIgnoresPartialFrames(t *testing.T) {
	r := NewRing(8, 2)
	if n := r.Write([]float32{1, 2, 3}); n != 1 {
		t.Fatalf("Write of 1.5 frames accepted %d, want 1", n)
	}
	dst := []float32{-1, -1, -1}
	if n := r.Read(dst); n != 1 {
		t.Fatalf("Read returned %d frames, want 1", n)
	}
	if dst[0] != 1 || dst[1] != 2 || dst[2] != -1 {
		t.Fatalf("dst = %v, want [1 2 -1]", dst)
	}
}

// TestRingConcurrentSPSC streams a known sequence through the ring from one
// goroutine to another. Run with -race to check the publication ordering.
func TestRingConcurrentSPSC(t *testing.T) {
	const total = 200_000
	r := NewRing(64, 2)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		buf := make([]float32, 2*17)
		for sent := 0; sent < total; {
			n := min(17, total-sent)
			for i := 0; i < n; i++ {
				buf[2*i] = float32(sent + i)
				buf[2*i+1] = -float32(sent + i)
			}
			// Spin until the consumer drains enough space; fine for a test.
			for w := 0; w < n; {
				w += r.Write(buf[2*w : 2*n])
			}
			sent += n
		}
	}()

	buf := make([]float32, 2*23)
	for got := 0; got < total; {
		n := r.Read(buf)
		for i := 0; i < n; i++ {
			if buf[2*i] != float32(got) || buf[2*i+1] != -float32(got) {
				t.Fatalf("frame %d = (%v, %v)", got, buf[2*i], buf[2*i+1])
			}
			got++
		}
	}
	wg.Wait()
}

func TestRingDoesNotAllocate(t *testing.T) {
	r := NewRing(1024, 2)
	block := make([]float32, 512)
	allocs := testing.AllocsPerRun(1000, func() {
		r.Write(block)
		r.Read(block)
	})
	if allocs != 0 {
		t.Fatalf("Write+Read allocated %.1f times per run", allocs)
	}
}

func BenchmarkRingWriteRead256Stereo(b *testing.B) {
	r := NewRing(1024, 2)
	block := make([]float32, 256*2)
	b.SetBytes(int64(len(block) * 4))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r.Write(block)
		r.Read(block)
	}
}
