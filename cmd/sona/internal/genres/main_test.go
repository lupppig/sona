package main

import "testing"

func TestNumericVersion(t *testing.T) {
	for in, want := range map[string][3]uint16{
		"v0.1.0":            {0, 1, 0},
		"1.2.3":             {1, 2, 3},
		"v0.1.0-3-gabc1234": {0, 1, 0},
		"132974e-dirty":     {0, 0, 0},
		"dev":               {0, 0, 0},
		"v99999.0.0":        {0, 0, 0},
	} {
		a, b, c := numericVersion(in)
		if [3]uint16{a, b, c} != want {
			t.Errorf("numericVersion(%q) = %d.%d.%d, want %v", in, a, b, c, want)
		}
	}
}
