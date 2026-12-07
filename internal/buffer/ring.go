// Package buffer provides the bounded, preallocated sample queues that sit
// between audio producers and the real-time render path.
package buffer

import (
	"fmt"
	"sync/atomic"
)

// cacheLine is a conservative cache-line size for x86-64 and arm64. It is
// only used for padding, so overestimating costs a few bytes per ring.
const cacheLine = 64

// Ring is a single-producer, single-consumer queue of interleaved float32
// samples with a fixed capacity in frames.
//
// At most one goroutine may call Write and at most one goroutine may call
// Read at any moment; the two sides may run concurrently. Callers that cannot
// guarantee this must serialize each side themselves. Len and Free may be
// called from anywhere and return advisory snapshots.
//
// Read and Write never allocate, lock or block, so Read is safe to call from
// an audio callback.
//
// head and tail are monotonically increasing frame counters rather than
// wrapped indices, which makes full and empty unambiguous without wasting a
// slot. A uint64 counter will not overflow in any realistic process lifetime
// (millions of years at 48 kHz).
type Ring struct {
	buf      []float32
	channels int
	mask     uint64 // capacity in frames minus one; capacity is a power of two

	_    [cacheLine]byte
	head atomic.Uint64 // frames written; advanced only by the producer
	_    [cacheLine - 8]byte
	tail atomic.Uint64 // frames read; advanced only by the consumer
	_    [cacheLine - 8]byte
}

// NewRing returns a ring holding at least frames frames of the given channel
// count. The capacity is rounded up to a power of two so positions can be
// computed with a mask instead of a division.
func NewRing(frames, channels int) *Ring {
	if frames <= 0 || channels <= 0 {
		panic(fmt.Sprintf("buffer: invalid ring size %d frames x %d channels", frames, channels))
	}
	capFrames := 1
	for capFrames < frames {
		capFrames <<= 1
	}
	return &Ring{
		buf:      make([]float32, capFrames*channels),
		channels: channels,
		mask:     uint64(capFrames - 1),
	}
}

// Capacity returns the ring capacity in frames.
func (r *Ring) Capacity() int { return int(r.mask + 1) }

// Len returns the number of frames currently queued.
func (r *Ring) Len() int {
	// Load tail first: tail only grows, so reading it before head can never
	// produce a length larger than the capacity.
	tail := r.tail.Load()
	return int(r.head.Load() - tail)
}

// Free returns the number of frames that can be written without loss.
func (r *Ring) Free() int { return r.Capacity() - r.Len() }

// Write appends whole frames from src and returns the number of frames
// accepted. Frames that do not fit are not written; the caller decides
// whether that counts as an overrun. A trailing partial frame in src is
// ignored.
func (r *Ring) Write(src []float32) int {
	head := r.head.Load()
	free := r.mask + 1 - (head - r.tail.Load())
	n := min(uint64(len(src)/r.channels), free)
	if n == 0 {
		return 0
	}
	r.copyIn(head, src[:n*uint64(r.channels)])
	// The atomic store publishes the copied samples to the consumer: Go's
	// atomics are sequentially consistent, so a Read that observes the new
	// head also observes the data written before it.
	r.head.Store(head + n)
	return int(n)
}

// Read moves up to len(dst)/channels frames into dst and returns the number
// of frames read. Samples in dst beyond the returned count are untouched.
func (r *Ring) Read(dst []float32) int {
	tail := r.tail.Load()
	avail := r.head.Load() - tail
	n := min(uint64(len(dst)/r.channels), avail)
	if n == 0 {
		return 0
	}
	r.copyOut(tail, dst[:n*uint64(r.channels)])
	r.tail.Store(tail + n)
	return int(n)
}

func (r *Ring) copyIn(pos uint64, src []float32) {
	start := int(pos&r.mask) * r.channels
	c := copy(r.buf[start:], src)
	copy(r.buf, src[c:])
}

func (r *Ring) copyOut(pos uint64, dst []float32) {
	start := int(pos&r.mask) * r.channels
	c := copy(dst, r.buf[start:])
	copy(dst[c:], r.buf)
}
