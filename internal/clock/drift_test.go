package clock

import (
	"math"
	"math/rand"
	"testing"
)

// simulation models a producer and a consumer on independent clocks with a
// queue between them. The producer delivers fixed-size blocks at its
// (drifted) rate with random delivery jitter; the consumer takes 256-frame
// blocks at the nominal rate, scaled by the controller's correction.
type simulation struct {
	rate          float64 // nominal sample rate
	drift         float64 // producer clock error, fraction
	producerBlock int
	jitter        float64 // max producer delivery lateness, seconds
	target        int
	seconds       float64
}

type simResult struct {
	minFill, maxFill float64 // after settling
	meanAdj          float64 // over the second half
	underruns        int     // whole run
}

func (s simulation) run(t *testing.T) simResult {
	t.Helper()
	const consumerBlock = 256
	rng := rand.New(rand.NewSource(1))
	d := NewDriftController(s.target, s.rate)

	// The queue starts at the target, as it would after prebuffering.
	fill := float64(s.target)
	produced := 0.0 // frames the producer's clock has generated
	delivered := 0.0
	nextDelivery := float64(s.producerBlock) / (s.rate * (1 + s.drift))

	res := simResult{minFill: math.Inf(1), maxFill: math.Inf(-1)}
	var adjSum float64
	var adjN int
	ratio := 1.0
	callbacks := int(s.seconds * s.rate / consumerBlock)
	for k := 1; k <= callbacks; k++ {
		now := float64(k*consumerBlock) / s.rate
		// Deliver every producer block whose (jittered) time has passed.
		for nextDelivery <= now {
			fill += float64(s.producerBlock)
			delivered += float64(s.producerBlock)
			produced += float64(s.producerBlock)
			nextDelivery = (produced+float64(s.producerBlock))/(s.rate*(1+s.drift)) + rng.Float64()*s.jitter
		}
		take := consumerBlock * ratio
		if fill < take {
			res.underruns++
			fill = 0
		} else {
			fill -= take
		}
		ratio = d.Update(int(fill), consumerBlock)

		if now > s.seconds/2 {
			res.minFill = math.Min(res.minFill, fill)
			res.maxFill = math.Max(res.maxFill, fill)
		}
		if now > s.seconds/2 {
			adjSum += d.Adjustment()
			adjN++
		}
	}
	res.meanAdj = adjSum / float64(adjN)
	return res
}

func TestDriftControllerHoldsQueueAgainstClockMismatch(t *testing.T) {
	for _, drift := range []float64{-300e-6, -50e-6, 0, 80e-6, 500e-6} {
		sim := simulation{
			rate: 48000, drift: drift, producerBlock: 480, jitter: 0.004,
			target: 960, seconds: 300,
		}
		res := sim.run(t)
		t.Logf("drift %+4.0f ppm: fill %.0f..%.0f, correction %+.1f ppm, underruns %d",
			drift*1e6, res.minFill, res.maxFill, res.meanAdj*1e6, res.underruns)
		if res.underruns != 0 {
			t.Errorf("drift %v: %d underruns", drift, res.underruns)
		}
		// Steady state: the fill stays within one producer block plus jitter
		// of the target.
		if res.minFill < 960-700 || res.maxFill > 960+700 {
			t.Errorf("drift %v: fill ranged %.0f..%.0f, want within ±700 of 960", drift, res.minFill, res.maxFill)
		}
		// The correction converges to the actual clock mismatch.
		if math.Abs(res.meanAdj-drift) > 10e-6 {
			t.Errorf("drift %v: mean correction %v, want within 10 ppm", drift, res.meanAdj)
		}
	}
}

func TestDriftControllerWithoutCorrectionUnderruns(t *testing.T) {
	// Sanity check for the simulation itself: with the controller's output
	// ignored, a 300 ppm slow producer must eventually starve the consumer.
	sim := simulation{rate: 48000, drift: -300e-6, producerBlock: 480, target: 960, seconds: 300}
	const consumerBlock = 256
	fill, produced := 960.0, 0.0
	next := 480 / (48000 * (1 - 300e-6))
	underruns := 0
	for k := 1; k <= int(sim.seconds*sim.rate/consumerBlock); k++ {
		now := float64(k*consumerBlock) / sim.rate
		for next <= now {
			fill += 480
			produced += 480
			next = (produced + 480) / (48000 * (1 - 300e-6))
		}
		if fill < consumerBlock {
			underruns++
			fill = 0
		} else {
			fill -= consumerBlock
		}
	}
	if underruns == 0 {
		t.Fatal("uncorrected simulation never underran; the drift test would prove nothing")
	}
}

func TestDriftControllerIsBounded(t *testing.T) {
	d := NewDriftController(1000, 48000)
	for i := 0; i < 10000; i++ {
		r := d.Update(100000, 256) // persistently far too full
		if r > 1+MaxAdjustment+1e-12 {
			t.Fatalf("ratio %v exceeds bound", r)
		}
	}
	// Anti-windup: once the queue is back on target the correction must
	// unwind promptly instead of staying pinned at the limit.
	var r float64
	for i := 0; i < 2000; i++ { // ~10 s
		r = d.Update(1000, 256)
	}
	if r > 1+MaxAdjustment/2 {
		t.Fatalf("ratio still %v after 10 s on target", r)
	}
}

func TestDriftControllerDoesNotAllocate(t *testing.T) {
	d := NewDriftController(1000, 48000)
	if a := testing.AllocsPerRun(100, func() { d.Update(900, 256) }); a != 0 {
		t.Fatalf("Update allocated %.1f times", a)
	}
}
