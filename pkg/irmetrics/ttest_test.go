package irmetrics

import (
	"math"
	"testing"
)

var thirtyDifferences = []float64{
	0.12, -0.05, 0.30, 0.08, -0.22, 0.15, 0.04, 0.27, -0.10, 0.18,
	0.02, 0.09, -0.15, 0.21, 0.06, -0.03, 0.25, 0.11, -0.08, 0.14,
	0.00, 0.19, -0.12, 0.07, 0.16, -0.01, 0.23, 0.05, -0.18, 0.10,
}

// Bounds from scipy 1.18: stats.t.interval(0.90, n-1, loc=mean, scale=sd/sqrt(n)).
func TestPairedTInterval_MatchesScipy(t *testing.T) {
	tests := []struct {
		name        string
		differences []float64
		low, high   float64
	}{
		{name: "eight queries", differences: []float64{0.01, -0.02, 0.015, 0.0, -0.01, 0.02, 0.005, -0.005}, low: -0.007064846745647347, high: 0.010814846745647342},
		{name: "ten queries", differences: []float64{0.12, -0.05, 0.30, 0.08, -0.22, 0.15, 0.04, 0.27, -0.10, 0.18}, low: -0.018017827228039435, high: 0.1720178272280394},
		{name: "six queries", differences: []float64{0.20, 0.25, 0.22, 0.18, 0.24, 0.21}, low: 0.19542619181616783, high: 0.23790714151716552},
		{name: "thirty queries", differences: thirtyDifferences, low: 0.02024177675849314, high: 0.1050915565748402},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := PairedTInterval(tc.differences, 0.90)

			if !ok {
				t.Fatal("no interval")
			}
			if math.Abs(got.Low-tc.low) > 1e-9 || math.Abs(got.High-tc.high) > 1e-9 {
				t.Errorf("interval = [%v, %v], want [%v, %v]", got.Low, got.High, tc.low, tc.high)
			}
		})
	}
}

func TestPairedTInterval_ConstantDifferencesGiveAPoint(t *testing.T) {
	got, ok := PairedTInterval([]float64{0.03, 0.03, 0.03, 0.03}, 0.90)

	if !ok {
		t.Fatal("no interval")
	}
	for name, v := range map[string]float64{"mean": got.Mean, "low": got.Low, "high": got.High} {
		if math.Abs(v-0.03) > 1e-12 {
			t.Errorf("%s = %v, want 0.03", name, v)
		}
	}
}

func TestPairedTInterval_NeedsTwoQueries(t *testing.T) {
	if _, ok := PairedTInterval([]float64{0.2}, 0.90); ok {
		t.Error("one difference has no spread, so no interval")
	}
}

func TestInterval_WithinMargin(t *testing.T) {
	tests := []struct {
		name     string
		interval Interval
		want     bool
	}{
		{name: "inside", interval: Interval{Mean: 0.0019, Low: -0.0071, High: 0.0108}, want: true},
		{name: "straddling the upper margin", interval: Interval{Mean: 0.077, Low: -0.018, High: 0.172}, want: false},
		{name: "straddling both margins", interval: Interval{Mean: 0, Low: -0.06, High: 0.06}, want: false},
		{name: "outside above", interval: Interval{Mean: 0.2167, Low: 0.1954, High: 0.2379}, want: false},
		{name: "outside below", interval: Interval{Mean: -0.1114, Low: -0.1291, High: -0.0937}, want: false},
		{name: "a point inside", interval: Interval{Mean: 0.03, Low: 0.03, High: 0.03}, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.interval.Within(0.05); got != tc.want {
				t.Errorf("[%v, %v].Within(0.05) = %v, want %v", tc.interval.Low, tc.interval.High, got, tc.want)
			}
		})
	}
}

// (t.ppf(0.975, n-1) + t.ppf(0.8, n-1)) * sd / sqrt(n) from scipy 1.18. For the
// thirty: (2.045229642132704 + 0.8541919858818552) * 0.1367589 / sqrt(30).
func TestMinimumDetectableGap_MatchesTheFormula(t *testing.T) {
	tests := []struct {
		name        string
		differences []float64
		want        float64
	}{
		{name: "thirty queries", differences: thirtyDifferences, want: 0.07239461290710619},
		{name: "ten queries", differences: []float64{0.12, -0.05, 0.30, 0.08, -0.22, 0.15, 0.04, 0.27, -0.10, 0.18}, want: 0.16304744156516443},
		{name: "seven queries", differences: []float64{-0.12, -0.09, -0.15, -0.11, -0.10, -0.13, -0.08}, want: 0.03054252579871619},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := MinimumDetectableGap(tc.differences, Design{Alpha: 0.05, Power: 0.8})

			if !ok {
				t.Fatal("no gap")
			}
			if math.Abs(got-tc.want) > 1e-9 {
				t.Errorf("gap = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMinimumDetectableGap_IsZeroForConstantDifferences(t *testing.T) {
	got, ok := MinimumDetectableGap([]float64{0.1, 0.1, 0.1}, Design{Alpha: 0.05, Power: 0.8})

	if !ok || math.Abs(got) > 1e-12 {
		t.Errorf("gap = %v (ok %v), want 0", got, ok)
	}
}
