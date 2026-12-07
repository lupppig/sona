package main

import (
	"slices"
	"testing"
)

func TestToggleDevice(t *testing.T) {
	for _, c := range []struct {
		route []string
		id    string
		want  []string
	}{
		{nil, "a", []string{"a"}},
		{[]string{"a"}, "b", []string{"a", "b"}},
		{[]string{"a", "b"}, "a", []string{"b"}},
		{[]string{"a", "b", "c"}, "b", []string{"a", "c"}},
		{[]string{"a"}, "a", []string{}},
	} {
		in := slices.Clone(c.route)
		got := toggleDevice(c.route, c.id)
		if !slices.Equal(got, c.want) {
			t.Errorf("toggleDevice(%v, %q) = %v, want %v", c.route, c.id, got, c.want)
		}
		if !slices.Equal(c.route, in) {
			t.Errorf("toggleDevice modified its input %v to %v", in, c.route)
		}
	}
}

func TestDescribeFormat(t *testing.T) {
	for _, c := range []struct {
		rate, ch int
		want     string
	}{
		{48000, 2, "48 kHz · stereo"},
		{44100, 2, "44.1 kHz · stereo"},
		{48000, 6, "48 kHz · 5.1"},
		{96000, 3, "96 kHz · 3 channels"},
	} {
		if got := describeFormat(c.rate, c.ch); got != c.want {
			t.Errorf("describeFormat(%d, %d) = %q, want %q", c.rate, c.ch, got, c.want)
		}
	}
}

func TestPlurals(t *testing.T) {
	if got := copies(1) + ", " + copies(2) + ", " + plural(1, "app") + ", " + plural(3, "app"); got != "1 copy, 2 copies, 1 app, 3 apps" {
		t.Errorf("got %q", got)
	}
}
