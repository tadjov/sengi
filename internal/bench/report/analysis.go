package report

import (
	"hash/fnv"
	"log/slog"
	"slices"

	"github.com/tadjov/sengi/internal/bench/spec"
	"github.com/tadjov/sengi/pkg/irmetrics"
)

// The analysis plan, fixed before the runs it scores so neither the tested
// metric nor the margin can be chosen after seeing a result.
const (
	// TestedK is the cutoff of the one tested metric, the standard nDCG.
	TestedK int = 10
	// PermutationSeed seeds the sign flips of every pair alike.
	PermutationSeed uint64  = 20261122
	Alpha           float64 = 0.05
	Power           float64 = 0.8
	// EquivalenceMargin bounds the gap TOST may call on par.
	EquivalenceMargin float64 = 0.05
)

var testedMetric = ndcgHeader(TestedK, LinearNDCGGain)

func newAnalysisPlan() *AnalysisPlan {
	return &AnalysisPlan{
		TestedMetric:          testedMetric,
		PermutationFlips:      irmetrics.PermutationFlips,
		PermutationSeed:       PermutationSeed,
		Alpha:                 Alpha,
		Power:                 Power,
		EquivalenceMargin:     EquivalenceMargin,
		EquivalenceConfidence: 1 - 2*Alpha,
	}
}

// computeSignificance tests every engine pair in the job on the standard
// nDCG@10 over the job's judged queries, a failed cell scoring 0. A job that
// did not score at K = 10 has no tests.
func computeSignificance(scope jobScope) []PairwiseSignificance {
	if !slices.Contains(scope.kValues, TestedK) {
		return nil
	}
	engines := scope.job.EngineNames
	var results []PairwiseSignificance
	for i := range engines {
		for j := i + 1; j < len(engines); j++ {
			pair := pairedScores{a: spec.JobEngine{Engine: engines[i]}, b: spec.JobEngine{Engine: engines[j]}}
			for _, qID := range scope.job.QueryOrder {
				if !scope.judged[qID] {
					continue
				}
				pair.scoresA = append(pair.scoresA, scope.scoresOf(qID, pair.a.Engine).NDCGLinear[TestedK])
				pair.scoresB = append(pair.scoresB, scope.scoresOf(qID, pair.b.Engine).NDCGLinear[TestedK])
			}
			if len(pair.scoresA) > 0 {
				results = append(results, comparePair(pair))
			}
		}
	}
	adjustWithinFamily(results)
	return results
}

// compareAcrossJobs tests each declared comparison on the judged queries both
// of its cells answered, and adjusts them as one family. A comparison whose
// job did not run, or that shares no answered query, is skipped.
func compareAcrossJobs(scopes map[string]jobScope, comparisons []spec.Comparison) []PairwiseSignificance {
	var results []PairwiseSignificance
	for _, c := range comparisons {
		scopeA, ranA := scopes[c.A.Job]
		scopeB, ranB := scopes[c.B.Job]
		if !ranA || !ranB || !slices.Contains(scopeA.kValues, TestedK) {
			slog.Warn("comparison skipped: a job did not run or scored no nDCG@10", "a", c.A.String(), "b", c.B.String())
			continue
		}
		pair := pairedScores{a: c.A, b: c.B}
		for _, qID := range scopeA.job.QueryOrder {
			if !scopeA.judged[qID] || !scopeB.judged[qID] || !scopeA.answered(qID, c.A.Engine) || !scopeB.answered(qID, c.B.Engine) {
				continue
			}
			pair.scoresA = append(pair.scoresA, scopeA.scoresOf(qID, c.A.Engine).NDCGLinear[TestedK])
			pair.scoresB = append(pair.scoresB, scopeB.scoresOf(qID, c.B.Engine).NDCGLinear[TestedK])
		}
		if len(pair.scoresA) == 0 {
			slog.Warn("comparison skipped: no judged query both cells answered", "a", c.A.String(), "b", c.B.String())
			continue
		}
		results = append(results, comparePair(pair))
	}
	adjustWithinFamily(results)
	return results
}

// pairedScores lines scoresA and scoresB up by query. Job is empty on both
// sides of a pair within one job.
type pairedScores struct {
	a, b             spec.JobEngine
	scoresA, scoresB []float64
}

// comparePair seeds the bootstrap from the two cells, so a report regenerated
// from the same results is identical.
func comparePair(pair pairedScores) PairwiseSignificance {
	differences := make([]float64, len(pair.scoresA))
	for i := range pair.scoresA {
		differences[i] = pair.scoresA[i] - pair.scoresB[i]
	}
	seed := fnv.New64a()
	_, _ = seed.Write([]byte(pair.a.Job + "\x00" + pair.a.Engine + "\x00" + pair.b.Job + "\x00" + pair.b.Engine + "\x00" + testedMetric))
	meanDifference := irmetrics.BootstrapMean(differences, seed.Sum64())
	permutationP := irmetrics.PairedPermutationP(differences, PermutationSeed)

	result := PairwiseSignificance{
		EngineA: pair.a.Engine, EngineB: pair.b.Engine, JobA: pair.a.Job, JobB: pair.b.Job,
		Metric: testedMetric, QueryCount: len(differences),
		MeanDifference: &meanDifference,
		PermutationP:   &permutationP,
	}
	if test := irmetrics.Wilcoxon(pair.scoresA, pair.scoresB); test != nil {
		result.W, result.P = test.W, test.P
	} else {
		result.Untestable, result.P = true, 1
	}
	if interval, ok := irmetrics.PairedTInterval(differences, 1-2*Alpha); ok {
		onPar := interval.Within(EquivalenceMargin)
		result.EquivalenceInterval, result.OnPar = &interval, &onPar
	}
	if gap, ok := irmetrics.MinimumDetectableGap(differences, irmetrics.Design{Alpha: Alpha, Power: Power}); ok {
		result.MinimumDetectableGap = &gap
	}
	return result
}

// adjustWithinFamily Holm-corrects the permutation and the Wilcoxon p-values
// of one family apart, and marks significance from the permutation's.
func adjustWithinFamily(results []PairwiseSignificance) {
	permutation := make([]float64, len(results))
	wilcoxon := make([]float64, len(results))
	for i, r := range results {
		permutation[i], wilcoxon[i] = *r.PermutationP, r.P
	}
	for i, adjusted := range irmetrics.Holm(permutation) {
		results[i].PermutationAdjustedP = &adjusted
		results[i].Stars = irmetrics.SignificanceStars(adjusted)
	}
	for i, adjusted := range irmetrics.Holm(wilcoxon) {
		results[i].AdjustedP = &adjusted
	}
}

// leastSensitive is the pair with the largest detectable gap; nil when no pair has one.
func leastSensitive(results []PairwiseSignificance) *Sensitivity {
	var worst *Sensitivity
	for _, r := range results {
		if r.MinimumDetectableGap == nil || (worst != nil && *r.MinimumDetectableGap <= worst.MinimumDetectableGap) {
			continue
		}
		worst = &Sensitivity{EngineA: r.EngineA, EngineB: r.EngineB, QueryCount: r.QueryCount, MinimumDetectableGap: *r.MinimumDetectableGap}
	}
	return worst
}
