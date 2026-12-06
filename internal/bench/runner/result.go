package runner

import (
	"github.com/google/uuid"
	"github.com/tadjov/sengi/internal/bench/origin"
	"github.com/tadjov/sengi/pkg/irmetrics"
)

type QueryResult struct {
	QueryID       string
	Category      string
	EngineName    string
	RequestDigest string
	Scores        irmetrics.ScoreSet
	RankedDocIDs  []uuid.UUID
	ReturnedCount int
	CorpusMatches *int64
	Latency       LatencyStats
	// ServerLatency is nil when the engine reports no server time.
	ServerLatency *LatencyStats
	// UnstableIterations are the iterations, from 1, that rank differently from the first.
	UnstableIterations []int
	Error              error
}

type JobResult struct {
	JobName string
	// Origin is the job's query filter; empty when it ran every query of its suite.
	Origin      origin.Origin
	Results     map[string]map[string]QueryResult // [queryID][engineName]
	QueryOrder  []string
	EngineNames []string
}

type BenchmarkResult struct {
	Jobs   []*JobResult
	Config Config
}
