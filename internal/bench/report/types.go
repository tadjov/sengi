package report

import (
	"runtime"
	"time"

	"github.com/google/uuid"
	"github.com/tadjov/sengi/internal/bench/meta"
	"github.com/tadjov/sengi/internal/bench/origin"
	"github.com/tadjov/sengi/internal/bench/runner"
	"github.com/tadjov/sengi/pkg/irmetrics"
)

// Report is what bench run writes: Provenance says what produced it and from
// which artifacts, Environment what it ran against.
type Report struct {
	SchemaVersion int            `json:"schema_version"`
	Provenance    meta.Meta      `json:"provenance"`
	Environment   RunEnvironment `json:"environment"`
	Jobs          []JobReport    `json:"jobs"`
	// Comparisons test the spec's declared cells of different jobs, Holm-adjusted
	// as one family of their own.
	Comparisons []PairwiseSignificance `json:"comparisons,omitempty"`
	Config      ReportConfig           `json:"config"`
	Settings    RunSettings            `json:"settings"`
	// Analysis is nil in reports made before the plan was fixed.
	Analysis *AnalysisPlan `json:"analysis,omitempty"`
}

// AnalysisPlan is how every test in the report was run, fixed before any run
// it scores.
type AnalysisPlan struct {
	TestedMetric     string `json:"tested_metric"`
	PermutationFlips int    `json:"permutation_flips"`
	// PermutationSeed seeds every pair's sign flips; settings.seed is the engine order's.
	PermutationSeed uint64  `json:"permutation_seed"`
	Alpha           float64 `json:"alpha"`
	Power           float64 `json:"power"`
	// EquivalenceMargin is the ± bound the TOST interval must lie inside for a pair to be on par.
	EquivalenceMargin     float64 `json:"equivalence_margin"`
	EquivalenceConfidence float64 `json:"equivalence_confidence"`
	// DuplicateGroups is the groups file novelty nDCG counted copies by, relative
	// to the track; empty when the run scored no novelty nDCG.
	DuplicateGroups string `json:"duplicate_groups,omitempty"`
}

// RunEnvironment is what a run ran against: engines, corpus and host.
type RunEnvironment struct {
	Engines  map[string]EngineInfo `json:"engines"`
	Corpus   CorpusInfo            `json:"corpus,omitempty"`
	Platform PlatformInfo          `json:"platform"`
}

type EngineInfo struct {
	Type       string           `json:"type"`
	Connection string           `json:"connection"`
	Version    string           `json:"version,omitempty"`
	Index      *IndexProvenance `json:"index,omitempty"`
}

type CorpusInfo struct {
	Name      string           `json:"name,omitempty"`
	DocCount  int64            `json:"doc_count,omitempty"`
	IndexName string           `json:"index_name,omitempty"`
	PerEngine map[string]int64 `json:"per_engine,omitempty"`
}

type PlatformInfo struct {
	GoVersion string `json:"go_version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	NumCPU    int    `json:"num_cpu"`
}

func NewPlatformInfo() PlatformInfo {
	return PlatformInfo{
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		NumCPU:    runtime.NumCPU(),
	}
}

type JobReport struct {
	JobName string
	// Origin is the job's query filter; empty when it ran every query of its suite.
	Origin origin.Origin `json:",omitempty"`
	// QueryCount is how many queries the job ran, judged or not.
	QueryCount int
	Aggregated []AggregatedEntry
	// Empty when the suite tags fewer than two categories. Categories are
	// described, never tested.
	ByCategory   []CategoryReport
	PerQuery     []Entry
	Significance []PairwiseSignificance
	// Sensitivity is nil when no pair has a detectable gap.
	Sensitivity *Sensitivity `json:",omitempty"`
}

// Sensitivity is the job's least sensitive engine pair: every pair detects a
// gap at least this large.
type Sensitivity struct {
	EngineA, EngineB     string
	QueryCount           int
	MinimumDetectableGap float64
}

type CategoryReport struct {
	Category   string
	QueryCount int
	Aggregated []AggregatedEntry
}

// PairwiseSignificance compares two engines on the tested metric over the
// queries they are paired on: within a job every judged query, a failed cell
// scoring 0; across jobs the judged queries both cells answered.
type PairwiseSignificance struct {
	EngineA string // reference engine (listed first in spec jobs[].engines)
	EngineB string // comparison engine
	// JobA and JobB are set on a cross-job comparison only.
	JobA       string `json:",omitempty"`
	JobB       string `json:",omitempty"`
	Metric     string // e.g. "NDCG@10 (gain rel)"
	QueryCount int
	// PermutationP is the paired permutation test's two-sided p, unadjusted, and
	// PermutationAdjustedP its Holm correction; nil in reports that predate it.
	PermutationP         *float64 `json:",omitempty"`
	PermutationAdjustedP *float64 `json:",omitempty"`
	W                    float64  // Wilcoxon W statistic
	P                    float64  // Wilcoxon two-tailed p-value, unadjusted
	// Untestable marks a pair with fewer than 4 non-zero differences, which
	// Wilcoxon cannot test. It keeps P = 1 so the Holm family still counts it.
	Untestable bool
	// AdjustedP is the Wilcoxon p, Holm-corrected in its own family.
	AdjustedP *float64
	Stars     string // from PermutationAdjustedP: "**" p<0.01 | "*" p<0.05 | "" not significant
	// MeanDifference is the mean of A − B with its 95% bootstrap interval.
	MeanDifference *irmetrics.Interval
	// EquivalenceInterval is the t interval of A − B that TOST reads, at
	// AnalysisPlan.EquivalenceConfidence. It and the fields after it are nil
	// with fewer than two paired queries.
	EquivalenceInterval *irmetrics.Interval `json:",omitempty"`
	// OnPar is true only when EquivalenceInterval lies inside ±EquivalenceMargin.
	OnPar *bool `json:",omitempty"`
	// MinimumDetectableGap is the smallest true gap these queries detect at the
	// plan's alpha and power.
	MinimumDetectableGap *float64 `json:",omitempty"`
}

type ReportConfig struct {
	KValues            []int
	RelevanceThreshold int
}

type Entry struct {
	QueryID       string
	Category      string
	JobName       string
	EngineName    string
	Judged        bool
	NDCG          map[int]float64
	NDCGLinear    map[int]float64 `json:",omitempty"`
	NoveltyNDCG   map[int]float64 `json:",omitempty"`
	Precision     map[int]float64
	Recall        map[int]float64
	F1            map[int]float64
	AP            float64
	RR            float64
	Bpref         float64
	ReturnedCount int
	CorpusMatches *int64
	Latency       LatencyStats
	// ServerLatency is nil for an engine that reports no server time.
	ServerLatency *LatencyStats `json:",omitempty"`
	Error         string
	// Ranking is what the engine returned, best first.
	Ranking []RankedDoc `json:",omitempty"`
}

// RankedDoc is one retrieved document. Engines report no scores today, so
// Score is derived from rank: it strictly decreases down the list, which is
// all trec_eval reads from it.
type RankedDoc struct {
	DocID uuid.UUID `json:"doc_id"`
	Score float64   `json:"score"`
}

type AggregatedEntry struct {
	EngineName string
	NDCG       map[int]float64
	NDCGStddev map[int]float64 // sample stddev of per-query NDCG — measures consistency
	NDCGLinear map[int]float64 `json:",omitempty"`
	// NDCGLinearStddev is the sample stddev of per-query NDCGLinear.
	NDCGLinearStddev map[int]float64 `json:",omitempty"`
	// NoveltyNDCG is nil when the run had no duplicate groups.
	NoveltyNDCG map[int]float64 `json:",omitempty"`
	Precision   map[int]float64
	Recall      map[int]float64
	F1          map[int]float64
	MAP         float64
	MRR         float64
	MBpref      float64
	// Latency covers only the queries every engine in the job answered;
	// LatencyExcludedQueries counts the rest.
	Latency                LatencyStats
	LatencyExcludedQueries int
	// ServerLatency covers the same queries as Latency; nil when the engine reports none.
	ServerLatency *LatencyStats `json:",omitempty"`
	QueryCount    int
	// JudgedCount is the size of the job's judged query set, the denominator
	// of every quality mean. A query this engine failed or had no block for
	// scores 0.
	JudgedCount int
	// ErrorCount includes queries this engine had no block for.
	ErrorCount int
	// JudgedCoverage is the share of retrieved docs within the largest K, over
	// the judged queries, that carry a grade. Ungraded docs score as
	// non-relevant, so a low value means the metrics above undercount. nil when
	// nothing was retrieved.
	JudgedCoverage *float64
}

type LatencyStats struct {
	Min         time.Duration         `json:"min"`
	Max         time.Duration         `json:"max"`
	Mean        time.Duration         `json:"mean"`
	Median      time.Duration         `json:"median"`
	Stddev      time.Duration         `json:"stddev"`
	Percentiles map[int]time.Duration `json:"percentiles"`
	SampleCount int                   `json:"sample_count"`
}

func fromRunnerServerLatency(s *runner.LatencyStats) *LatencyStats {
	if s == nil {
		return nil
	}
	stats := fromRunnerLatencyStats(*s)
	return &stats
}

func fromRunnerLatencyStats(s runner.LatencyStats) LatencyStats {
	return LatencyStats{
		Min:         s.Min,
		Max:         s.Max,
		Mean:        s.Mean,
		Median:      s.Median,
		Stddev:      s.Stddev,
		Percentiles: s.Percentiles,
		SampleCount: s.SampleCount,
	}
}

func (s LatencyStats) P50() time.Duration { return s.Percentiles[50] }
func (s LatencyStats) P75() time.Duration { return s.Percentiles[75] }
func (s LatencyStats) P90() time.Duration { return s.Percentiles[90] }
func (s LatencyStats) P95() time.Duration { return s.Percentiles[95] }
func (s LatencyStats) P99() time.Duration { return s.Percentiles[99] }

// RunSettings are the knobs a run was measured with. K is Config.KValues.
type RunSettings struct {
	Warmup     int `json:"warmup"`
	Iterations int `json:"iterations"`
	// Seed drew each query's engine order.
	Seed uint64 `json:"seed"`
	// QueryTimeout is the deadline each execution ran under.
	QueryTimeout time.Duration `json:"query_timeout"`
	// JobFilter is the --jobs selection; empty when the run took every job.
	JobFilter []string `json:"job_filter,omitempty"`
	// LatencyOnly marks a run made without judgments: its quality metrics are
	// absent, not zero.
	LatencyOnly bool `json:"latency_only"`
	// EngineParams are the template defaults each engine declares in the spec.
	EngineParams map[string]map[string]any `json:"engine_params,omitempty"`
	// Incomplete lists why the run cannot stand as the track's result. bench
	// run never points latest.json at a report that has any.
	Incomplete []string `json:"incomplete,omitempty"`
}
