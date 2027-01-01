package irmetrics

import (
	"math"
	"testing"
)

// Exact p-values enumerate all 2^n sign assignments in Python on the same
// 1e-12 grid: the share whose |sum| is at least the observed one.
func TestPairedPermutationP_MatchesExactEnumeration(t *testing.T) {
	tests := []struct {
		name        string
		differences []float64
		exact       float64
	}{
		{name: "ten queries", differences: []float64{0.12, -0.05, 0.30, 0.08, -0.22, 0.15, 0.04, 0.27, -0.10, 0.18}, exact: 0.17578125},
		{name: "ties and a zero", differences: []float64{0.5, 0.5, 0.5, -0.5, 0.0, 0.25}, exact: 0.375},
		{name: "twelve queries", differences: []float64{0.21, 0.13, 0.08, 0.30, -0.02, 0.17, 0.11, 0.05, 0.26, -0.04, 0.09, 0.14}, exact: 0.00244140625},
		{name: "four queries", differences: []float64{0.3, 0.1, -0.2, 0.05}, exact: 0.625},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := PairedPermutationP(tc.differences, 7)

			monteCarloError := math.Sqrt(tc.exact * (1 - tc.exact) / PermutationFlips)
			if tolerance := 5*monteCarloError + 1.0/PermutationFlips; math.Abs(got-tc.exact) > tolerance {
				t.Errorf("p = %v, want %v within %v", got, tc.exact, tolerance)
			}
		})
	}
}

func TestPairedPermutationP_SameSeedGivesTheSameP(t *testing.T) {
	differences := []float64{0.12, -0.05, 0.30, 0.08, -0.22, 0.15, 0.04, 0.27, -0.10, 0.18}

	first, second := PairedPermutationP(differences, 20261122), PairedPermutationP(differences, 20261122)

	if first != second {
		t.Errorf("seed 20261122 gave p = %v, then %v", first, second)
	}
}

func TestPairedPermutationP_IsOneWithoutAnyGap(t *testing.T) {
	tests := map[string][]float64{
		"every difference zero":           {0, 0, 0, 0, 0},
		"differences cancel to mean zero": {0.1, -0.1, 0.25, -0.25},
	}
	for name, differences := range tests {
		t.Run(name, func(t *testing.T) {
			if got := PairedPermutationP(differences, 7); got != 1 {
				t.Errorf("p = %v, want 1: every flip is at least as far from zero", got)
			}
		})
	}
}

// Every flip of 40 equal positive gaps but the identity lands closer to zero,
// so only the observed assignment counts: p = 1/(flips+1).
func TestPairedPermutationP_CountsTheObservedAssignment(t *testing.T) {
	differences := make([]float64, 40)
	for i := range differences {
		differences[i] = 0.1
	}

	got := PairedPermutationP(differences, 7)

	if want := 1.0 / (PermutationFlips + 1); math.Abs(got-want) > 1e-15 {
		t.Errorf("p = %v, want %v", got, want)
	}
}
