package sona

import (
	"errors"
	"fmt"
	"math"
	"sync/atomic"
)

// Errors returned by the engine. Use errors.Is to test for them; most are
// wrapped with additional context.
var (
	ErrClosed         = errors.New("sona: closed")
	ErrInvalidConfig  = errors.New("sona: invalid configuration")
	ErrUnknownDevice  = errors.New("sona: unknown device")
	ErrDeviceExists   = errors.New("sona: device already exists")
	ErrNotRouted      = errors.New("sona: stream is not routed to device")
	ErrFormatMismatch = errors.New("sona: incompatible audio formats")
	ErrBufferLength   = errors.New("sona: buffer length is not a whole number of frames")
)

// MaxChannels is the largest channel count the engine accepts.
const MaxChannels = 8

// MaxVolume is the largest linear gain accepted by the volume setters
// (about +12 dB). Mixed output is still clamped to [-1, 1].
const MaxVolume = 4

// Format describes interleaved float32 PCM, the engine's internal sample
// representation.
type Format struct {
	SampleRate int // frames per second, e.g. 48000
	Channels   int // interleaved channels per frame, 1..MaxChannels
}

// Validate reports whether f describes audio the engine can process.
func (f Format) Validate() error {
	if f.SampleRate < 8000 || f.SampleRate > 384000 {
		return fmt.Errorf("%w: sample rate %d Hz out of range [8000, 384000]", ErrInvalidConfig, f.SampleRate)
	}
	if f.Channels < 1 || f.Channels > MaxChannels {
		return fmt.Errorf("%w: channel count %d out of range [1, %d]", ErrInvalidConfig, f.Channels, MaxChannels)
	}
	return nil
}

func (f Format) String() string { return fmt.Sprintf("%d Hz/%dch", f.SampleRate, f.Channels) }

// StreamID identifies a stream within one Engine. IDs are not reused.
type StreamID uint64

// DeviceID identifies an output. For platform devices it is the native
// endpoint identifier, which stays stable across reconnects; for outputs
// added through AddOutput it is chosen by the caller.
type DeviceID string

func validateVolume(v float32) error {
	if v < 0 || v > MaxVolume || math.IsNaN(float64(v)) {
		return fmt.Errorf("%w: volume %v out of range [0, %d]", ErrInvalidConfig, v, MaxVolume)
	}
	return nil
}

// atomicFloat32 lets the control plane publish gain values that the render
// path reads without locking.
type atomicFloat32 struct{ bits atomic.Uint32 }

func (a *atomicFloat32) Load() float32   { return math.Float32frombits(a.bits.Load()) }
func (a *atomicFloat32) Store(v float32) { a.bits.Store(math.Float32bits(v)) }
