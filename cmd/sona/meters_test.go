package main

import (
	"math"
	"testing"
	"time"
)

func TestMeterPosition(t *testing.T) {
	for _, c := range []struct {
		peak, want float32
	}{
		{0, 0},
		{1, 1},
		{2, 1}, // above full scale clips to the top
		{float32(math.Pow(10, -24.0/20)), 0.5},
		{float32(math.Pow(10, -60.0/20)), 0}, // below the floor
	} {
		if got := meterPosition(c.peak); math.Abs(float64(got-c.want)) > 1e-4 {
			t.Errorf("meterPosition(%g) = %g, want %g", c.peak, got, c.want)
		}
	}
}

// TestMeterBallistics checks levels rise at once and fall at the set rate.
func TestMeterBallistics(t *testing.T) {
	var m meterState
	t0 := time.Unix(0, 0)
	if got := m.update("a", 1, t0); got != 1 {
		t.Fatalf("rise: %g, want 1", got)
	}
	m.at = t0
	// Half a second of silence falls 18 dB of the 48 dB scale.
	got := m.update("a", 0, t0.Add(500*time.Millisecond))
	if want := float32(1 - 18.0/48); math.Abs(float64(got-want)) > 1e-4 {
		t.Errorf("after 0.5 s: %g, want %g", got, want)
	}
	m.at = t0.Add(500 * time.Millisecond)
	if got := m.update("a", 0, t0.Add(10*time.Second)); got != 0 {
		t.Errorf("long after: %g, want 0", got)
	}
}
