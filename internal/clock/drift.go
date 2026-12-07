// Package clock reconciles audio produced on one clock with audio consumed
// on another.
//
// Two devices both nominally running at 48 kHz are driven by independent
// crystals that typically disagree by tens to hundreds of parts per
// million. Left uncorrected, a queue between them slowly fills (adding
// latency until it overruns) or drains (until it underruns). At 100 ppm
// that is one 256-frame underrun every 53 seconds.
package clock

import "math"

// MaxAdjustment bounds the rate correction DriftController will request, as
// a fraction of the nominal rate. 0.2% is far above real clock mismatch and
// shifts pitch by at most 3.5 cents, which listeners don't notice on music.
// Corrections hit this limit only after large disturbances, such as a
// producer stalling and then catching up.
const MaxAdjustment = 0.002

const (
	// naturalFreq and damping shape the closed loop's response to a step
	// in queue fill. 0.25 rad/s with critical damping settles in roughly
	// 15-20 seconds with no overshoot, slow enough that the correction is
	// inaudible and doesn't chase producer jitter.
	naturalFreq = 0.25
	damping     = 1.0
	// smoothingSeconds is the time constant of the low-pass filter on the
	// fill measurement, which removes the sawtooth caused by producers
	// writing in blocks.
	smoothingSeconds = 1.0
)

// DriftController is a PI controller that computes the playback-rate
// correction needed to keep a queue near a target fill level. It is
// updated once per render block and does not allocate. It is not safe for
// concurrent use.
type DriftController struct {
	target   float64 // frames
	rate     float64 // nominal frames per second
	kp, ki   float64
	smoothed float64 // low-passed fill error, frames
	integral float64 // integral term, as a rate adjustment
	adj      float64
	started  bool
}

// NewDriftController returns a controller holding a queue at targetFrames
// frames for a stream with the given nominal sample rate.
func NewDriftController(targetFrames int, sampleRate float64) *DriftController {
	// For a queue drained at rate R·(1+adj), fill error e obeys
	// de/dt = -R·adj + R·drift. With adj = kp·e + ki∫e the closed loop has
	// characteristic polynomial s² + R·kp·s + R·ki, so kp and ki follow
	// from the chosen natural frequency and damping.
	return &DriftController{
		target: float64(targetFrames),
		rate:   sampleRate,
		kp:     2 * damping * naturalFreq / sampleRate,
		ki:     naturalFreq * naturalFreq / sampleRate,
	}
}

// Update records the queue fill after elapsedFrames frames have been
// consumed since the previous update, and returns the factor by which the
// consumer should scale its nominal consumption rate. A factor above 1
// means the queue is too full and should drain faster.
func (d *DriftController) Update(fill, elapsedFrames int) float64 {
	e := float64(fill) - d.target
	dt := float64(elapsedFrames) / d.rate
	if !d.started {
		d.smoothed = e
		d.started = true
	} else {
		d.smoothed += (e - d.smoothed) * dt / (smoothingSeconds + dt)
	}
	// Conditional integration: stop accumulating while the output is
	// saturated in the same direction, so a long disturbance doesn't wind
	// the integrator up and cause a large overshoot afterwards.
	if !(d.adj >= MaxAdjustment && d.smoothed > 0) && !(d.adj <= -MaxAdjustment && d.smoothed < 0) {
		d.integral += d.ki * d.smoothed * dt
		d.integral = clamp(d.integral, MaxAdjustment)
	}
	d.adj = clamp(d.kp*d.smoothed+d.integral, MaxAdjustment)
	return 1 + d.adj
}

// Adjustment returns the most recent correction as a fraction of the
// nominal rate (multiply by 1e6 for ppm).
func (d *DriftController) Adjustment() float64 { return d.adj }

// Reset forgets the controller's state except for the integral term, which
// holds its estimate of the clock mismatch. Call it after the queue has
// been refilled following an underrun so the error transient doesn't
// carry over.
func (d *DriftController) Reset() {
	d.started = false
	d.smoothed = 0
}

func clamp(v, limit float64) float64 { return math.Max(-limit, math.Min(limit, v)) }
