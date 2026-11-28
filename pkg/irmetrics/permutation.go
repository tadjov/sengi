package irmetrics

import (
	"math"
	"math/rand/v2"
)

// PermutationFlips is how many random sign assignments PairedPermutationP draws.
const PermutationFlips = 100_000

// PairedPermutationP is the two-sided p-value of a paired randomization test
// on the mean of differences: each of PermutationFlips draws flips every
// difference's sign at random, and p is the share of draws, the observed
// assignment counted as one, whose mean is at least as far from zero as the
// observed mean. One seed always gives the same p.
func PairedPermutationP(differences []float64, seed uint64) float64 {
	gaps := onDifferenceGrid(differences)
	var observed int64
	for _, gap := range gaps {
		observed += gap
	}
	observed = absInt(observed)

	random := rand.New(rand.NewPCG(seed, seed))
	atLeastObserved := 0
	for range PermutationFlips {
		var flipped int64
		var signs uint64
		for i, gap := range gaps {
			if i%64 == 0 {
				signs = random.Uint64()
			}
			if signs&(1<<(i%64)) != 0 {
				flipped -= gap
			} else {
				flipped += gap
			}
		}
		if absInt(flipped) >= observed {
			atLeastObserved++
		}
	}
	return float64(atLeastObserved+1) / float64(PermutationFlips+1)
}

// onDifferenceGrid puts each difference in whole units of the grid Wilcoxon
// rounds to, so sums are exact and a flip that reaches the observed gap is
// never lost to float rounding.
func onDifferenceGrid(differences []float64) []int64 {
	gaps := make([]int64, len(differences))
	for i, d := range differences {
		gaps[i] = int64(math.Round(d * differencePrecision))
	}
	return gaps
}

func absInt(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
