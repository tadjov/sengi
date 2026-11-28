package report

import (
	"bytes"
	"fmt"
	"html"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/bench/runner"
	"github.com/tadjov/sengi/internal/bench/spec"
	"github.com/tadjov/sengi/pkg/irmetrics"
)

// scoredOn gives a cell standard NDCG@K of ndcg at every K and unrelated
// values for every other metric, so a test reads which metric was tested.
func scoredOn(qid, engine string, ndcg float64, kValues []int) runner.QueryResult {
	scores := irmetrics.ScoreSet{
		Judged:     true,
		NDCG:       make(map[int]float64),
		NDCGLinear: make(map[int]float64),
		Precision:  make(map[int]float64),
		Recall:     make(map[int]float64),
		F1:         make(map[int]float64),
		AP:         1 - ndcg,
		RR:         1,
		Bpref:      0.5,
	}
	for _, k := range kValues {
		scores.NDCG[k] = 1 - ndcg
		scores.NDCGLinear[k] = ndcg / 2
		scores.Precision[k] = 0.5
	}
	scores.NDCGLinear[10] = ndcg
	return runner.QueryResult{
		QueryID: qid, EngineName: engine, Scores: scores,
		Latency: runner.ComputeLatencyStats([]time.Duration{time.Millisecond}),
	}
}

type standardNDCGJob struct {
	name    string
	engines []string
	// ndcg[engine][i] is the engine's standard NDCG@10 on query i; NaN fails the cell.
	ndcg map[string][]float64
}

func standardNDCGRun(kValues []int, jobs ...standardNDCGJob) *runner.BenchmarkResult {
	judged := map[string]int{"11111111-1111-1111-1111-111111111111": 1}
	br := &runner.BenchmarkResult{
		Config: runner.Config{KValues: kValues, RelevanceThreshold: 1, Judgments: map[string]map[string]int{}},
	}
	for _, job := range jobs {
		jr := &runner.JobResult{JobName: job.name, EngineNames: job.engines, Results: make(map[string]map[string]runner.QueryResult)}
		for i := range job.ndcg[job.engines[0]] {
			qid := fmt.Sprintf("q%d", i)
			br.Config.Judgments[qid] = judged
			jr.QueryOrder = append(jr.QueryOrder, qid)
			jr.Results[qid] = make(map[string]runner.QueryResult)
			for _, engine := range job.engines {
				if v := job.ndcg[engine][i]; !math.IsNaN(v) {
					jr.Results[qid][engine] = scoredOn(qid, engine, v, kValues)
				} else {
					jr.Results[qid][engine] = failed(qid, engine)
				}
			}
		}
		br.Jobs = append(br.Jobs, jr)
	}
	return br
}

func byEnginePair(rows []PairwiseSignificance) map[string]PairwiseSignificance {
	pairs := make(map[string]PairwiseSignificance, len(rows))
	for _, row := range rows {
		pairs[row.EngineA+"-"+row.EngineB] = row
	}
	return pairs
}

var threeEngines = standardNDCGJob{
	name:    "three",
	engines: []string{"a", "b", "c"},
	ndcg: map[string][]float64{
		"a": {0.9, 0.8, 0.75, 0.6, 0.55, 0.4, 0.35},
		"b": {0.1, 0.85, 0.5, 0.2, 0.4, 0.37, 0.0},
		"c": {0.06, 0.03, 0.21, 0.1, 0.47, 0.02, 0.33},
	},
}

func TestGenerate_TestsOnlyTheStandardNDCGAt10(t *testing.T) {
	r := Generate(standardNDCGRun([]int{3, 5, 10}, threeEngines), nil)

	rows := r.Jobs[0].Significance
	require.NotEmpty(t, rows)
	pairs := byEnginePair(rows)
	assert.Len(t, pairs, len(rows), "one test per engine pair: nothing else, MRR included, is tested")
	for _, row := range rows {
		assert.Equal(t, "NDCG@10 (gain rel)", row.Metric)
	}
	require.NotNil(t, pairs["a-b"].MeanDifference)
	assert.InDelta(t, 1.93/7, pairs["a-b"].MeanDifference.Mean, 1e-12, "the mean gap of the standard NDCG@10")
}

// Exact p from enumerating all 2^7 sign flips in Python; Holm from statsmodels
// multipletests over the three pairs. Wilcoxon p from scipy.stats.wilcoxon
// (exact), adjusted in its own family of three.
func TestGenerate_PermutationAndWilcoxonAreHolmAdjustedApartAcrossEnginePairs(t *testing.T) {
	r := Generate(standardNDCGRun([]int{10}, threeEngines), nil)
	pairs := byEnginePair(r.Jobs[0].Significance)

	tests := []struct {
		pair                             string
		permutation, permutationAdjusted float64
		wilcoxon, wilcoxonAdjusted       float64
		stars                            string
	}{
		{pair: "a-b", permutation: 0.046875, permutationAdjusted: 0.09375, wilcoxon: 0.046875, wilcoxonAdjusted: 0.09375, stars: ""},
		{pair: "a-c", permutation: 0.015625, permutationAdjusted: 0.046875, wilcoxon: 0.015625, wilcoxonAdjusted: 0.046875, stars: "*"},
		{pair: "b-c", permutation: 0.28125, permutationAdjusted: 0.28125, wilcoxon: 0.296875, wilcoxonAdjusted: 0.296875, stars: ""},
	}
	for _, tc := range tests {
		t.Run(tc.pair, func(t *testing.T) {
			got, ok := pairs[tc.pair]
			require.True(t, ok)
			monteCarloError := 5*math.Sqrt(tc.permutation*(1-tc.permutation)/irmetrics.PermutationFlips) + 1e-5

			require.NotNil(t, got.PermutationP)
			require.NotNil(t, got.PermutationAdjustedP)
			assert.InDelta(t, tc.permutation, *got.PermutationP, monteCarloError)
			assert.InDelta(t, tc.permutationAdjusted, *got.PermutationAdjustedP, 3*monteCarloError)
			assert.Equal(t, tc.stars, got.Stars, "stars mark the Holm-adjusted permutation p")
			assert.InDelta(t, tc.wilcoxon, got.P, 1e-12)
			require.NotNil(t, got.AdjustedP)
			assert.InDelta(t, tc.wilcoxonAdjusted, *got.AdjustedP, 1e-12)
		})
	}
}

func TestGenerate_RecordsTheFixedPlanAndRepeatsItsP(t *testing.T) {
	first := Generate(standardNDCGRun([]int{10}, threeEngines), nil)
	second := Generate(standardNDCGRun([]int{10}, threeEngines), nil)

	require.NotNil(t, first.Analysis)
	assert.Equal(t, uint64(20261122), first.Analysis.PermutationSeed)
	assert.Equal(t, 100_000, first.Analysis.PermutationFlips)
	assert.InDelta(t, 0.05, first.Analysis.EquivalenceMargin, 1e-15)
	assert.InDelta(t, 0.05, first.Analysis.Alpha, 1e-15)
	assert.InDelta(t, 0.8, first.Analysis.Power, 1e-15)
	for pair, row := range byEnginePair(first.Jobs[0].Significance) {
		again := byEnginePair(second.Jobs[0].Significance)[pair]
		require.NotNil(t, row.PermutationP, pair)
		assert.Equal(t, *row.PermutationP, *again.PermutationP, pair)
	}
}

// base−near lies inside ±0.05, base−loose straddles 0.05, base−far lies above
// it. Bounds from scipy 1.18 stats.t.interval(0.90, n-1, mean, sd/sqrt(n)).
var equivalenceEngines = standardNDCGJob{
	name:    "equivalence",
	engines: []string{"base", "near", "loose", "far"},
	ndcg: map[string][]float64{
		"base":  {0.50, 0.40, 0.60, 0.30, 0.55, 0.45, 0.35, 0.65},
		"near":  {0.49, 0.42, 0.585, 0.3, 0.56, 0.43, 0.345, 0.655},
		"loose": {0.44, 0.43, 0.51, 0.29, 0.59, 0.37, 0.33, 0.58},
		"far":   {0.3, 0.15, 0.38, 0.12, 0.31, 0.24, 0.16, 0.42},
	},
}

func TestGenerate_OnParOnlyWhenTheNinetyPercentIntervalLiesInsideTheMargin(t *testing.T) {
	pairs := byEnginePair(Generate(standardNDCGRun([]int{10}, equivalenceEngines), nil).Jobs[0].Significance)

	tests := []struct {
		pair      string
		low, high float64
		onPar     bool
	}{
		{pair: "base-near", low: -0.007064846745647354, high: 0.010814846745647352, onPar: true},
		{pair: "base-loose", low: -0.001039545687217508, high: 0.06603954568721745, onPar: false},
		{pair: "base-far", low: 0.19859246798525565, high: 0.2314075320147443, onPar: false},
	}
	for _, tc := range tests {
		t.Run(tc.pair, func(t *testing.T) {
			got := pairs[tc.pair]
			require.NotNil(t, got.EquivalenceInterval)
			require.NotNil(t, got.OnPar)
			assert.InDelta(t, tc.low, got.EquivalenceInterval.Low, 1e-9)
			assert.InDelta(t, tc.high, got.EquivalenceInterval.High, 1e-9)
			assert.Equal(t, tc.onPar, *got.OnPar)
		})
	}
}

// (t.ppf(0.975, 7) + t.ppf(0.8, 7)) * sd / sqrt(8) from scipy 1.18.
func TestGenerate_SensitivityIsTheLeastSensitivePairsDetectableGap(t *testing.T) {
	job := standardNDCGJob{name: "sensitivity", engines: []string{"base", "near", "far"}, ndcg: equivalenceEngines.ndcg}

	report := Generate(standardNDCGRun([]int{10}, job), nil).Jobs[0]

	pairs := byEnginePair(report.Significance)
	for pair, want := range map[string]float64{"base-near": 0.015385873165509385, "base-far": 0.028238091068037718, "near-far": 0.03920752306626796} {
		require.NotNil(t, pairs[pair].MinimumDetectableGap, pair)
		assert.InDelta(t, want, *pairs[pair].MinimumDetectableGap, 1e-9, pair)
	}
	require.NotNil(t, report.Sensitivity)
	assert.Equal(t, "near", report.Sensitivity.EngineA)
	assert.Equal(t, "far", report.Sensitivity.EngineB)
	assert.InDelta(t, 0.03920752306626796, report.Sensitivity.MinimumDetectableGap, 1e-9)
}

func TestGenerate_IdenticalRankingsAreOnParWithNothingToDetect(t *testing.T) {
	scores := []float64{0.5, 0.4, 0.6, 0.3}
	job := standardNDCGJob{name: "index-ab", engines: []string{"noindex", "gin"}, ndcg: map[string][]float64{"noindex": scores, "gin": scores}}
	r := Generate(standardNDCGRun([]int{10}, job), nil)

	row := r.Jobs[0].Significance[0]
	require.NotNil(t, row.OnPar)
	assert.True(t, *row.OnPar)
	require.NotNil(t, row.PermutationP)
	assert.InDelta(t, 1.0, *row.PermutationP, 1e-15)
	require.NotNil(t, row.MinimumDetectableGap)
	assert.Zero(t, *row.MinimumDetectableGap)
	require.NoError(t, WriteJSON(r, filepath.Join(t.TempDir(), "report.json")), "nothing in the tests is NaN or Inf")
}

func TestGenerate_ComparesDeclaredCellsAcrossJobsOnTheQueriesBothAnswered(t *testing.T) {
	allWords := standardNDCGJob{name: "all-words", engines: []string{"tiger", "es"}, ndcg: map[string][]float64{
		"tiger": {0.6, 0.5, 0.7, 0.4, 0.65, 0.55, 0.45, 0.75},
		"es":    {0.62, 0.48, 0.69, 0.47, 0.66, 0.5, 0.52, 0.7},
	}}
	anyWord := standardNDCGJob{name: "any-word", engines: []string{"tiger"}, ndcg: map[string][]float64{
		"tiger": {0.5, 0.45, math.NaN(), 0.3, 0.6, 0.4, 0.4, 0.6},
	}}
	bs := &spec.BenchSpec{Comparisons: []spec.Comparison{
		{A: spec.JobEngine{Job: "all-words", Engine: "tiger"}, B: spec.JobEngine{Job: "any-word", Engine: "tiger"}},
		{A: spec.JobEngine{Job: "all-words", Engine: "es"}, B: spec.JobEngine{Job: "any-word", Engine: "tiger"}},
		{A: spec.JobEngine{Job: "all-words", Engine: "es"}, B: spec.JobEngine{Job: "filtered-out", Engine: "tiger"}},
	}}

	comparisons := Generate(standardNDCGRun([]int{10}, allWords, anyWord), &GenerateOptions{Spec: bs}).Comparisons

	// Exact p from all 2^7 sign flips of the seven shared queries; Wilcoxon p
	// from scipy.stats.wilcoxon(method="approx", correction=True), the
	// differences being tied; Holm over the two comparisons that ran
	// (statsmodels); means by hand.
	tests := []struct {
		engineA                string
		mean, low, high        float64
		permutation, holmed    float64
		wilcoxon, wilcoxonHolm float64
	}{
		{engineA: "tiger", mean: 0.65 / 7, low: 0.05981646929272411, high: 0.1258978164215616, permutation: 0.015625, holmed: 0.03125, wilcoxon: 0.021067886715212817, wilcoxonHolm: 0.042135773430425634},
		{engineA: "es", mean: 0.7 / 7, low: 0.06688167492175137, high: 0.1331183250782486, permutation: 0.015625, holmed: 0.03125, wilcoxon: 0.022014934443672862, wilcoxonHolm: 0.042135773430425634},
	}
	require.Len(t, comparisons, len(tests), "a comparison whose job did not run is skipped")
	for i, tc := range tests {
		t.Run(tc.engineA, func(t *testing.T) {
			got := comparisons[i]
			monteCarloError := 5*math.Sqrt(tc.permutation*(1-tc.permutation)/irmetrics.PermutationFlips) + 1e-5

			assert.Equal(t, "all-words", got.JobA)
			assert.Equal(t, tc.engineA, got.EngineA)
			assert.Equal(t, "any-word", got.JobB)
			assert.Equal(t, "tiger", got.EngineB)
			assert.Equal(t, 7, got.QueryCount, "the query any-word/tiger failed is left out, not scored 0")
			require.NotNil(t, got.MeanDifference)
			assert.InDelta(t, tc.mean, got.MeanDifference.Mean, 1e-12)
			require.NotNil(t, got.EquivalenceInterval)
			assert.InDelta(t, tc.low, got.EquivalenceInterval.Low, 1e-9)
			assert.InDelta(t, tc.high, got.EquivalenceInterval.High, 1e-9)
			require.NotNil(t, got.PermutationP)
			assert.InDelta(t, tc.permutation, *got.PermutationP, monteCarloError)
			require.NotNil(t, got.PermutationAdjustedP)
			assert.InDelta(t, tc.holmed, *got.PermutationAdjustedP, 2*monteCarloError)
			assert.InDelta(t, tc.wilcoxon, got.P, 1e-12)
			require.NotNil(t, got.AdjustedP)
			assert.InDelta(t, tc.wilcoxonHolm, *got.AdjustedP, 1e-12)
		})
	}
}

func TestGenerate_TestsPoolEveryJudgedQueryAcrossCategories(t *testing.T) {
	br := standardNDCGRun([]int{10}, threeEngines)
	jr := br.Jobs[0]
	for i, qid := range jr.QueryOrder {
		for engine, qr := range jr.Results[qid] {
			qr.Category = []string{"keyword", "phrase"}[i%2]
			jr.Results[qid][engine] = qr
		}
	}

	report := Generate(br, nil).Jobs[0]

	require.Len(t, report.ByCategory, 2)
	require.NotEmpty(t, report.Significance)
	for _, row := range report.Significance {
		assert.Equal(t, len(jr.QueryOrder), row.QueryCount, "categories are described, never tested")
	}
}

func TestGenerate_NoTestsWithoutNDCGAt10(t *testing.T) {
	r := Generate(standardNDCGRun([]int{3, 5}, threeEngines), nil)

	assert.Empty(t, r.Jobs[0].Significance)
	assert.Nil(t, r.Jobs[0].Sensitivity)
	var out bytes.Buffer
	WriteTable(r, &out)
	assert.Contains(t, out.String(), "NDCG@10 is not among the K values")
}

func TestGenerate_AveragesNoveltyNDCGWhenTheRunHasDuplicateGroups(t *testing.T) {
	br := standardNDCGRun([]int{10}, standardNDCGJob{name: "novelty", engines: []string{"pg", "es"}, ndcg: map[string][]float64{
		"pg": {0.8, 0.6, math.NaN()},
		"es": {0.7, 0.7, 0.7},
	}})
	br.Config.DuplicateGroups = irmetrics.DuplicateGroups{}
	for _, qid := range br.Jobs[0].QueryOrder {
		for engine, qr := range br.Jobs[0].Results[qid] {
			if qr.Error == nil {
				qr.Scores.NoveltyNDCG = map[int]float64{10: qr.Scores.NDCGLinear[10] / 2}
			}
			br.Jobs[0].Results[qid][engine] = qr
		}
	}

	agg := aggregatedByEngine(Generate(br, nil).Jobs[0].Aggregated)

	assert.InDelta(t, (0.4+0.3+0)/3, agg["pg"].NoveltyNDCG[10], 1e-12, "the failed query scores 0")
	assert.InDelta(t, 0.35, agg["es"].NoveltyNDCG[10], 1e-12)
}

func TestGenerate_WithoutDuplicateGroupsOrComparisonsReportsAsBefore(t *testing.T) {
	r := Generate(standardNDCGRun([]int{10}, threeEngines), &GenerateOptions{Spec: &spec.BenchSpec{}})

	assert.Empty(t, r.Comparisons)
	for _, agg := range r.Jobs[0].Aggregated {
		assert.Nil(t, agg.NoveltyNDCG, agg.EngineName)
	}
	var terminal, markdown bytes.Buffer
	WriteTable(r, &terminal)
	WriteMarkdown(r, &markdown)
	page, err := RenderHTML(r)
	require.NoError(t, err)
	_, htmlTables, _ := strings.Cut(string(page), "</details>")
	for name, out := range map[string]string{"table": terminal.String(), "markdown": markdown.String(), "html": htmlTables} {
		assert.NotContains(t, out, "Novelty NDCG", name)
		assert.NotContains(t, out, "Cross-Job", name)
	}
}

func planReport() *Report {
	return &Report{
		Config:   ReportConfig{KValues: []int{10}, RelevanceThreshold: 2},
		Analysis: newAnalysisPlan(),
		Jobs: []JobReport{{
			JobName:  "all-words",
			PerQuery: []Entry{{QueryID: "q1", EngineName: "tiger", Judged: true}},
			Aggregated: []AggregatedEntry{
				{EngineName: "tiger", JudgedCount: 30, QueryCount: 30, NDCGLinear: map[int]float64{10: 0.61}, NoveltyNDCG: map[int]float64{10: 0.5432}},
				{EngineName: "es", JudgedCount: 30, QueryCount: 30, NDCGLinear: map[int]float64{10: 0.58}, NoveltyNDCG: map[int]float64{10: 0.5123}},
			},
			Significance: []PairwiseSignificance{{
				EngineA: "tiger", EngineB: "es", Metric: "NDCG@10 (gain rel)", QueryCount: 30,
				MeanDifference: &irmetrics.Interval{Mean: 0.0312, Low: 0.0051, High: 0.0587},
				PermutationP:   ptr(0.0217), PermutationAdjustedP: ptr(0.0434), Stars: "*",
				W: 120, P: 0.0311, AdjustedP: ptr(0.0622),
				EquivalenceInterval:  &irmetrics.Interval{Mean: 0.0312, Low: 0.0093, High: 0.0531},
				OnPar:                pairOnPar(false),
				MinimumDetectableGap: ptr(0.0645),
			}},
			Sensitivity: &Sensitivity{EngineA: "tiger", EngineB: "es", QueryCount: 30, MinimumDetectableGap: 0.0645},
		}},
		Comparisons: []PairwiseSignificance{{
			JobA: "all-words", EngineA: "tiger", JobB: "any-word", EngineB: "tiger", Metric: "NDCG@10 (gain rel)", QueryCount: 29,
			MeanDifference: &irmetrics.Interval{Mean: -0.0042, Low: -0.0101, High: 0.0019},
			PermutationP:   ptr(0.1834), PermutationAdjustedP: ptr(0.1834),
			W: 160, P: 0.2101, AdjustedP: ptr(0.2101),
			EquivalenceInterval:  &irmetrics.Interval{Mean: -0.0042, Low: -0.0091, High: 0.0007},
			OnPar:                pairOnPar(true),
			MinimumDetectableGap: ptr(0.0133),
		}},
	}
}

func pairOnPar(onPar bool) *bool { return &onPar }

func TestWriters_ShowThePlanColumns(t *testing.T) {
	r := planReport()
	var terminal, markdown bytes.Buffer
	WriteTable(r, &terminal)
	WriteMarkdown(r, &markdown)
	page, err := RenderHTML(r)
	require.NoError(t, err)

	views := map[string]string{"table": terminal.String(), "markdown": markdown.String(), "html": html.UnescapeString(string(page))}
	for name, out := range views {
		t.Run(name, func(t *testing.T) {
			for _, want := range []string{
				"0.0217", "0.0434", // permutation p, raw and Holm
				"0.0311", "0.0622", // Wilcoxon p, raw and Holm
				"+0.0093, +0.0531", // the 90% interval TOST reads
				"0.0645",           // the pair's detectable gap
				"0.5432",           // novelty NDCG@10
				"20261122",         // the permutation seed
				"all-words/tiger", "any-word/tiger", "0.1834",
			} {
				assert.Contains(t, out, want)
			}
			assert.Regexp(t, `(?i)novelty ndcg@10 \(gain rel\)`, out)
			assert.Regexp(t, `0\.0645 or more`, out, "the job's sensitivity line")
			assert.Regexp(t, `\byes\b`, lineContaining(out, "any-word/tiger"), "on par")
			assert.Regexp(t, `\bno\b`, lineContaining(out, "0.0434"), "not shown on par")
		})
	}
}

func TestWriters_ShowAbsentPermutationColumnsForAReportThatPredatesThem(t *testing.T) {
	r := &Report{
		Config: ReportConfig{KValues: []int{10}, RelevanceThreshold: 1},
		Jobs: []JobReport{{
			JobName:    "legacy",
			PerQuery:   []Entry{{QueryID: "q1", EngineName: "a", Judged: true}},
			Aggregated: []AggregatedEntry{{EngineName: "a", JudgedCount: 1, QueryCount: 1}},
			Significance: []PairwiseSignificance{
				{EngineA: "a", EngineB: "b", Metric: "NDCG@10", W: 2, P: 0.0123, AdjustedP: ptr(0.0369), Stars: "*"},
				{EngineA: "a", EngineB: "b", Metric: "MAP", W: 3, P: 0.0456, AdjustedP: ptr(0.0912)},
			},
		}},
	}
	var terminal, markdown bytes.Buffer

	WriteTable(r, &terminal)
	WriteMarkdown(r, &markdown)

	row := lineContaining(terminal.String(), "0.0123")
	assert.NotContains(t, row, "*", "its stars came from Wilcoxon, not the permutation test the column reports")
	assert.GreaterOrEqual(t, strings.Count(row, "—"), 2, "permutation p and its Holm value are absent")
	for name, out := range map[string]string{"table": terminal.String(), "markdown": markdown.String()} {
		assert.Contains(t, lineContaining(out, "0.0123"), "NDCG@10", name)
		assert.Contains(t, lineContaining(out, "0.0456"), "MAP", name)
	}
}

func TestWriteJSON_CarriesThePlanAndEveryTest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	r := planReport()
	r.SchemaVersion = 1

	require.NoError(t, WriteJSON(r, path))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	read, err := ReadJSON(path)
	require.NoError(t, err)

	for _, key := range []string{`"permutation_seed": 20261122`, `"permutation_flips": 100000`, `"equivalence_margin": 0.05`, `"comparisons"`} {
		assert.Contains(t, string(data), key)
	}
	assert.Equal(t, r.Analysis, read.Analysis)
	assert.Equal(t, r.Jobs[0].Significance, read.Jobs[0].Significance)
	assert.Equal(t, r.Jobs[0].Sensitivity, read.Jobs[0].Sensitivity)
	assert.Equal(t, r.Comparisons, read.Comparisons)
}
