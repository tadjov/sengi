package runner

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/bench/engine"
	"github.com/tadjov/sengi/internal/bench/origin"
	"github.com/tadjov/sengi/internal/bench/spec"
)

// originTrack is a suite of two editorial queries and one orcas query, each
// carrying its id as the statement, under the given jobs.
func originTrack(t *testing.T, jobs ...spec.Job) *spec.BenchSpec {
	t.Helper()
	suitePath := filepath.Join(t.TempDir(), "suite.yaml")
	require.NoError(t, os.WriteFile(suitePath, []byte(`schema_version: 1
id: origin_suite
queries:
  - id: written-1
    engines: { a: "written-1", b: "written-1" }
  - id: clicked-1
    origin: orcas
    engines: { a: "clicked-1", b: "clicked-1" }
  - id: written-2
    origin: editorial
    engines: { a: "written-2", b: "written-2" }
`), 0o644))
	for i := range jobs {
		jobs[i].Suite = suitePath
	}
	return &spec.BenchSpec{
		ID: "origin",
		Engines: map[string]spec.Engine{
			"a": {Type: spec.EnginePostgres},
			"b": {Type: spec.EnginePostgres},
		},
		Jobs: jobs,
	}
}

type originRun struct {
	result *BenchmarkResult
	// sent[engine] are the statements the engine executed, sorted.
	sent map[string][]string
}

func runOnce(t *testing.T, cfg Config, bs *spec.BenchSpec) originRun {
	t.Helper()
	a, b := &recordingExecutor{name: "a"}, &recordingExecutor{name: "b"}
	cfg.WarmupRuns, cfg.Runs = 0, 1

	result, err := New(cfg).RunAll(context.Background(), bs, map[string]engine.Executor{"a": a, "b": b})

	require.NoError(t, err)
	run := originRun{result: result, sent: map[string][]string{}}
	for _, executor := range []*recordingExecutor{a, b} {
		run.sent[executor.name] = slices.Sorted(slices.Values(executor.seen))
	}
	return run
}

func TestRunAll_AJobRunsOnlyTheQueriesOfItsOrigin(t *testing.T) {
	tests := []struct {
		name   string
		origin origin.Origin
		want   []string
	}{
		{name: "no origin runs every query", origin: "", want: []string{"written-1", "clicked-1", "written-2"}},
		{name: "orcas", origin: origin.Orcas, want: []string{"clicked-1"}},
		{name: "editorial takes the queries that state no origin too", origin: origin.Editorial, want: []string{"written-1", "written-2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bs := originTrack(t, spec.Job{Name: "job", Origin: tt.origin, Engines: []string{"a", "b"}})

			run := runOnce(t, DefaultConfig(), bs)

			job := run.result.Jobs[0]
			assert.Equal(t, tt.want, job.QueryOrder)
			assert.Equal(t, tt.origin, job.Origin)
			assert.ElementsMatch(t, tt.want, run.sent["a"])
			assert.ElementsMatch(t, tt.want, run.sent["b"])
			assert.Len(t, job.Results, len(tt.want), "a query outside the job has no result to score")
		})
	}
}

func TestLoadSuites_RefusesAJobWhoseOriginMatchesNoQuery(t *testing.T) {
	suitePath := filepath.Join(t.TempDir(), "suite.yaml")
	require.NoError(t, os.WriteFile(suitePath, []byte(`schema_version: 1
id: editorial_suite
queries:
  - id: written-1
    engines: { a: "written-1" }
`), 0o644))
	bs := &spec.BenchSpec{
		Engines: map[string]spec.Engine{"a": {Type: spec.EnginePostgres}},
		Jobs: []spec.Job{
			{Name: "every-query", Suite: suitePath, Engines: []string{"a"}},
			{Name: "real-queries", Suite: suitePath, Origin: origin.Orcas, Engines: []string{"a"}},
		},
	}

	_, err := LoadSuites(bs)

	require.Error(t, err)
	assert.ErrorContains(t, err, "real-queries")
	assert.ErrorContains(t, err, "orcas")
}

// A job needs a block only for the queries it runs.
func TestLoadSuites_AJobNeedsNoBlockForAQueryOutsideItsOrigin(t *testing.T) {
	suitePath := filepath.Join(t.TempDir(), "suite.yaml")
	require.NoError(t, os.WriteFile(suitePath, []byte(`schema_version: 1
id: partial_suite
queries:
  - id: written-1
    engines: { a: "written-1", b: "written-1" }
  - id: clicked-1
    origin: orcas
    engines: { a: "clicked-1" }
`), 0o644))
	engines := map[string]spec.Engine{"a": {Type: spec.EnginePostgres}, "b": {Type: spec.EnginePostgres}}

	_, editorialOnly := LoadSuites(&spec.BenchSpec{Engines: engines, Jobs: []spec.Job{
		{Name: "written", Suite: suitePath, Origin: origin.Editorial, Engines: []string{"a", "b"}},
	}})
	_, everyQuery := LoadSuites(&spec.BenchSpec{Engines: engines, Jobs: []spec.Job{
		{Name: "every-query", Suite: suitePath, Engines: []string{"a", "b"}},
	}})

	require.NoError(t, editorialOnly)
	require.Error(t, everyQuery)
	assert.ErrorContains(t, everyQuery, "clicked-1")
}

func TestRunAll_JobsSharingASuite(t *testing.T) {
	jobs := func() []spec.Job {
		return []spec.Job{
			{Name: "every-query", Engines: []string{"a"}},
			{Name: "real-queries", Origin: origin.Orcas, Engines: []string{"a", "b"}},
		}
	}

	t.Run("a measured run measures each job's cells for that job", func(t *testing.T) {
		run := runOnce(t, DefaultConfig(), originTrack(t, jobs()...))

		assert.Equal(t, []string{"clicked-1", "clicked-1", "written-1", "written-2"}, run.sent["a"])
		assert.Equal(t, []string{"clicked-1"}, run.sent["b"])
	})

	t.Run("collecting rankings runs each query on each engine once", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.SkipAnsweredCells = true

		run := runOnce(t, cfg, originTrack(t, jobs()...))

		assert.Equal(t, []string{"clicked-1", "written-1", "written-2"}, run.sent["a"])
		assert.Equal(t, []string{"clicked-1"}, run.sent["b"])
	})
}
