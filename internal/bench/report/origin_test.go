package report

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/bench/engine"
	"github.com/tadjov/sengi/internal/bench/origin"
	"github.com/tadjov/sengi/internal/bench/runner"
	"github.com/tadjov/sengi/internal/bench/spec"
	"github.com/tadjov/sengi/pkg/irmetrics"
)

// rankExecutor ranks the relevant doc at orcasRank for a statement holding
// "clicked" and at editorialRank for any other, under docs no judge graded.
type rankExecutor struct {
	relevant                 uuid.UUID
	orcasRank, editorialRank int
}

func (e rankExecutor) Execute(_ context.Context, req engine.Request) (*engine.Execution, error) {
	rank := e.editorialRank
	if strings.Contains(req.Query, "clicked") {
		rank = e.orcasRank
	}
	ranking := make([]uuid.UUID, 0, rank)
	for range rank - 1 {
		ranking = append(ranking, uuid.New())
	}
	return &engine.Execution{RankedDocIDs: append(ranking, e.relevant)}, nil
}

func (rankExecutor) Name() string { return "rank" }
func (rankExecutor) Close() error { return nil }

// On the seven orcas queries a beats b beats c on every query, so each pair's
// exact two-sided permutation p is 2/2^7 and Holm over the job's three pairs
// gives 3 × 2/2^7. The three editorial queries reverse the order: a family
// that counted them, or the other job's pairs, would not reach that p.
func TestGenerate_AJobOverOneOriginTestsOnlyThatOriginsQueries(t *testing.T) {
	var queries strings.Builder
	queryIDs := []string{
		"written-1", "clicked-1", "clicked-2", "written-2", "clicked-3",
		"clicked-4", "clicked-5", "written-3", "clicked-6", "clicked-7",
	}
	relevant := uuid.New()
	judgments := map[string]map[string]int{}
	for _, id := range queryIDs {
		queries.WriteString("  - id: " + id + "\n")
		if strings.HasPrefix(id, "clicked") {
			queries.WriteString("    origin: orcas\n")
		}
		queries.WriteString("    engines: { a: \"" + id + "\", b: \"" + id + "\", c: \"" + id + "\" }\n")
		judgments[id] = map[string]int{relevant.String(): 1}
	}
	suitePath := filepath.Join(t.TempDir(), "suite.yaml")
	require.NoError(t, os.WriteFile(suitePath, []byte("schema_version: 1\nid: origin_suite\nqueries:\n"+queries.String()), 0o644))
	engines := []string{"a", "b", "c"}
	bs := &spec.BenchSpec{
		ID: "origin",
		Engines: map[string]spec.Engine{
			"a": {Type: spec.EnginePostgres}, "b": {Type: spec.EnginePostgres}, "c": {Type: spec.EnginePostgres},
		},
		Jobs: []spec.Job{
			{Name: "every-query", Suite: suitePath, Engines: engines},
			{Name: "real-queries", Suite: suitePath, Origin: origin.Orcas, Engines: engines},
		},
	}
	cfg := runner.DefaultConfig()
	cfg.KValues, cfg.WarmupRuns, cfg.Runs, cfg.Judgments = []int{10}, 0, 1, judgments

	result, err := runner.New(cfg).RunAll(context.Background(), bs, map[string]engine.Executor{
		"a": rankExecutor{relevant: relevant, orcasRank: 1, editorialRank: 3},
		"b": rankExecutor{relevant: relevant, orcasRank: 2, editorialRank: 2},
		"c": rankExecutor{relevant: relevant, orcasRank: 3, editorialRank: 1},
	})
	require.NoError(t, err)
	r := Generate(result, &GenerateOptions{Spec: bs})

	require.Len(t, r.Jobs, 2)
	everyQuery, realQueries := r.Jobs[0], r.Jobs[1]
	assert.Empty(t, everyQuery.Origin)
	assert.Equal(t, 10, everyQuery.QueryCount)
	assert.Equal(t, origin.Orcas, realQueries.Origin)
	assert.Equal(t, 7, realQueries.QueryCount)

	for _, entry := range realQueries.PerQuery {
		assert.Contains(t, entry.QueryID, "clicked", "the job scores only orcas queries")
	}
	for _, aggregated := range realQueries.Aggregated {
		assert.Equal(t, 7, aggregated.JudgedCount, aggregated.EngineName)
	}

	const exactP = 2.0 / 128
	monteCarloError := 5*math.Sqrt(exactP*(1-exactP)/irmetrics.PermutationFlips) + 1e-5
	require.Len(t, realQueries.Significance, 3)
	for _, pair := range realQueries.Significance {
		name := pair.EngineA + "-" + pair.EngineB
		assert.Equal(t, 7, pair.QueryCount, name)
		require.NotNil(t, pair.PermutationP, name)
		require.NotNil(t, pair.PermutationAdjustedP, name)
		assert.InDelta(t, exactP, *pair.PermutationP, monteCarloError, name)
		assert.InDelta(t, 3*exactP, *pair.PermutationAdjustedP, 3*monteCarloError, name)
	}
}
