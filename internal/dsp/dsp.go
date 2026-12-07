// Package dsp contains the sample-level operations used by the render path.
//
// Every function works on caller-owned slices of interleaved float32 samples
// and must not allocate, because they run inside audio callbacks.
package dsp

// CanConvertChannels reports whether MixInto can map srcCh-channel audio onto
// dstCh channels.
//
// Only identity, mono fan-out and mono fold-down are supported for now.
// Layout-aware conversions (for example 5.1 to stereo) need speaker-position
// metadata the engine doesn't carry yet, and guessing would produce wrong
// downmixes.
func CanConvertChannels(srcCh, dstCh int) bool {
	return srcCh == dstCh || srcCh == 1 || dstCh == 1
}

// MixInto adds frames frames of src (srcCh channels) into dst (dstCh
// channels), converting the channel layout and scaling by a gain that moves
// linearly from g0 towards g1 over the block, reaching g1 on the last frame.
//
// Ramping instead of stepping avoids the audible click ("zipper noise") that
// a sudden gain change causes partway through a waveform.
//
// The caller must ensure CanConvertChannels(srcCh, dstCh) and that both
// slices hold at least frames frames.
func MixInto(dst []float32, dstCh int, src []float32, srcCh int, frames int, g0, g1 float32) {
	if frames <= 0 || (g0 == 0 && g1 == 0) {
		return
	}
	step := (g1 - g0) / float32(frames)
	dst = dst[:frames*dstCh]
	src = src[:frames*srcCh]

	switch {
	case srcCh == dstCh:
		for f := 0; f < frames; f++ {
			g := g0 + step*float32(f+1)
			o := f * dstCh
			for c := 0; c < dstCh; c++ {
				dst[o+c] += src[o+c] * g
			}
		}
	case srcCh == 1:
		for f := 0; f < frames; f++ {
			v := src[f] * (g0 + step*float32(f+1))
			o := f * dstCh
			for c := 0; c < dstCh; c++ {
				dst[o+c] += v
			}
		}
	case dstCh == 1:
		// Average rather than sum so a fold-down of correlated channels keeps
		// the same level instead of gaining by the channel count.
		scale := 1 / float32(srcCh)
		for f := 0; f < frames; f++ {
			var sum float32
			o := f * srcCh
			for c := 0; c < srcCh; c++ {
				sum += src[o+c]
			}
			dst[f] += sum * scale * (g0 + step*float32(f+1))
		}
	default:
		panic("dsp: unsupported channel conversion")
	}
}

// Clamp limits every sample to [-1, 1] and returns how many samples were
// out of range. NaN samples are replaced with silence and counted, so a
// faulty producer cannot push invalid values to an output device.
//
// This is a hard clip: it protects the device but is audible when it
// triggers. The returned count is how clipping is surfaced in diagnostics.
func Clamp(buf []float32) int {
	clipped := 0
	for i, v := range buf {
		switch {
		case v > 1:
			buf[i] = 1
		case v < -1:
			buf[i] = -1
		case v != v: // NaN
			buf[i] = 0
		default:
			continue
		}
		clipped++
	}
	return clipped
}

// Int16ToFloat32 converts signed 16-bit PCM to float32 in [-1, 1). It
// converts min(len(dst), len(src)) samples.
//
// Dividing by 32768 maps -32768 to exactly -1.0 and keeps the conversion
// symmetric with the usual float-to-int16 path.
func Int16ToFloat32(dst []float32, src []int16) {
	n := min(len(dst), len(src))
	for i := 0; i < n; i++ {
		dst[i] = float32(src[i]) / 32768
	}
}
