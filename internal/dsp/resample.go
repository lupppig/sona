package dsp

import (
	"fmt"
	"math"
)

// MaxRatioDeviation bounds how far SetRatio may move the conversion ratio
// from the nominal one given to NewResampler. Real device clocks differ by
// well under 0.1%; the margin leaves room for a drift controller's transient
// corrections without letting a runaway controller audibly change pitch.
const MaxRatioDeviation = 0.01

const (
	// resampleHalfTaps is the number of input frames used on each side of
	// the interpolation point. 64 taps with the Kaiser window below gives a
	// transition band of roughly 8% of Nyquist; fewer taps widen it quickly.
	resampleHalfTaps = 32
	// resamplePhases is the number of precomputed fractional positions.
	// Coefficients between them are linearly interpolated.
	resamplePhases = 256
	// kaiserBeta trades stopband attenuation against transition width.
	kaiserBeta = 8.0
	// cutoffScale places the filter cutoff below the lower Nyquist so the
	// transition band ends near it and little energy aliases back.
	cutoffScale = 0.91
)

// Resampler converts interleaved float32 audio between sample rates using
// windowed-sinc interpolation. The ratio can be nudged on every block,
// which is how drift correction speeds playback up or slows it down.
//
// It is designed for a pull loop on a real-time thread:
//
//	need := rs.Need(n)                 // input frames required for n outputs
//	got := source.Read(rs.Input(need)) // fill the returned slice
//	rs.Commit(got)
//	produced := rs.Process(dst, n)     // fewer than n if the source ran dry
//
// None of these methods allocate. A Resampler is not safe for concurrent
// use.
type Resampler struct {
	channels int
	width    int       // coefficients per phase (2 * resampleHalfTaps)
	table    []float32 // resamplePhases+1 rows of width coefficients

	nominal float64 // ratio given to NewResampler
	ratio   float64 // current input frames consumed per output frame

	// buf holds input frames: already-consumed history the filter still
	// needs, followed by unread input. pos is the fractional index in buf
	// of the next output frame's centre.
	buf   []float32
	avail int
	pos   float64
}

// NewResampler returns a resampler consuming ratio input frames per output
// frame (input rate / output rate), sized to produce up to maxOutFrames
// frames per Process call.
func NewResampler(channels int, ratio float64, maxOutFrames int) *Resampler {
	if channels <= 0 || maxOutFrames <= 0 || !(ratio > 0) || math.IsInf(ratio, 0) {
		panic(fmt.Sprintf("dsp: invalid resampler (channels %d, ratio %v, max frames %d)", channels, ratio, maxOutFrames))
	}
	half := resampleHalfTaps
	r := &Resampler{
		channels: channels,
		width:    2 * half,
		table:    sincTable(half, resamplePhases, cutoffScale*min(1, 1/ratio)),
		nominal:  ratio,
		ratio:    ratio,
	}
	maxIn := int(math.Ceil(float64(maxOutFrames)*ratio*(1+MaxRatioDeviation))) + 1
	r.buf = make([]float32, (r.width+maxIn)*channels)
	// Start with half frames of silence as history so the first output can
	// be computed as soon as half frames of real input arrive. This is the
	// resampler's latency.
	r.avail = half
	r.pos = float64(half - 1)
	return r
}

// SetRatio sets the conversion ratio for subsequent output, clamped to
// within MaxRatioDeviation of the nominal ratio.
func (r *Resampler) SetRatio(ratio float64) {
	lo, hi := r.nominal*(1-MaxRatioDeviation), r.nominal*(1+MaxRatioDeviation)
	r.ratio = min(max(ratio, lo), hi)
}

// Ratio returns the current conversion ratio.
func (r *Resampler) Ratio() float64 { return r.ratio }

// Need returns how many more input frames must be committed before Process
// can produce frames output frames.
func (r *Resampler) Need(frames int) int {
	if frames <= 0 {
		return 0
	}
	last := r.pos + float64(frames-1)*r.ratio
	return max(int(last)+r.width/2+1-r.avail, 0)
}

// Input returns a slice with room for up to frames input frames, to be
// filled by the caller and then reported with Commit. It may be shorter
// than requested if frames exceeds what one Process call can consume.
func (r *Resampler) Input(frames int) []float32 {
	r.compact()
	ch := r.channels
	frames = min(frames, len(r.buf)/ch-r.avail)
	return r.buf[r.avail*ch : (r.avail+frames)*ch]
}

// Commit records that the first frames frames of the last Input slice hold
// valid audio.
func (r *Resampler) Commit(frames int) { r.avail += frames }

// Process writes up to frames output frames into dst, overwriting it, and
// returns how many it produced. It produces fewer than requested only when
// not enough input has been committed.
func (r *Resampler) Process(dst []float32, frames int) int {
	ch, w, half := r.channels, r.width, r.width/2
	n := 0
	for ; n < frames; n++ {
		i := int(r.pos)
		if i+half >= r.avail {
			break
		}
		pf := (r.pos - float64(i)) * resamplePhases
		j := int(pf)
		frac := float32(pf - float64(j))
		c0 := r.table[j*w : j*w+w]
		c1 := r.table[(j+1)*w : (j+1)*w+w]
		in := r.buf[(i-half+1)*ch : (i+half+1)*ch]
		out := dst[n*ch : n*ch+ch]
		// Mono and stereo get dedicated loops: they are nearly all real
		// traffic, and the generic loop's per-tap sub-slicing costs about
		// twice as much.
		switch ch {
		case 1:
			var acc float32
			c1, in := c1[:len(c0)], in[:len(c0)]
			for t, c := range c0 {
				acc += in[t] * (c + frac*(c1[t]-c))
			}
			out[0] = acc
		case 2:
			var l, rr float32
			c1 := c1[:len(c0)] // equal lengths let the compiler drop bounds checks
			for t, c := range c0 {
				c += frac * (c1[t] - c)
				x := in[2*t : 2*t+2 : 2*t+2]
				l += x[0] * c
				rr += x[1] * c
			}
			out[0], out[1] = l, rr
		default:
			clear(out)
			for t := 0; t < w; t++ {
				c := c0[t] + frac*(c1[t]-c0[t])
				x := in[t*ch : t*ch+ch]
				for k := range out {
					out[k] += x[k] * c
				}
			}
		}
		r.pos += r.ratio
	}
	return n
}

// compact discards input frames the filter no longer needs, making room at
// the end of buf.
func (r *Resampler) compact() {
	drop := int(r.pos) - r.width/2 + 1
	if drop <= 0 {
		return
	}
	ch := r.channels
	copy(r.buf, r.buf[drop*ch:r.avail*ch])
	r.avail -= drop
	r.pos -= float64(drop)
}

// sincTable builds phases+1 rows of Kaiser-windowed sinc coefficients. Row j
// holds the filter evaluated at input offsets k-j/phases for
// k = -half+1 .. half, with cutoff expressed as a fraction of the input
// Nyquist frequency. Each row is normalized to unity DC gain so constant
// signals pass unchanged whatever the fractional position.
func sincTable(half, phases int, cutoff float64) []float32 {
	w := 2 * half
	table := make([]float32, (phases+1)*w)
	i0beta := besselI0(kaiserBeta)
	for j := 0; j <= phases; j++ {
		f := float64(j) / float64(phases)
		row := make([]float64, w)
		var sum float64
		for t := 0; t < w; t++ {
			x := float64(t-half+1) - f
			win := 0.0
			if u := x / float64(half); u >= -1 && u <= 1 {
				win = besselI0(kaiserBeta*math.Sqrt(1-u*u)) / i0beta
			}
			row[t] = cutoff * sinc(cutoff*x) * win
			sum += row[t]
		}
		for t := range row {
			table[j*w+t] = float32(row[t] / sum)
		}
	}
	return table
}

func sinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	return math.Sin(math.Pi*x) / (math.Pi * x)
}

// besselI0 is the zeroth-order modified Bessel function of the first kind,
// evaluated by its power series, which converges quickly for the arguments
// used by the Kaiser window.
func besselI0(x float64) float64 {
	sum, term := 1.0, 1.0
	for k := 1; k < 50; k++ {
		term *= (x / (2 * float64(k))) * (x / (2 * float64(k)))
		sum += term
		if term < sum*1e-12 {
			break
		}
	}
	return sum
}
