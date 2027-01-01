package engine_test

import (
	"context"
	"iter"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/bench/engine"
	"github.com/tadjov/sengi/internal/bench/runner"
	"github.com/tadjov/sengi/internal/bench/spec"
	"github.com/tadjov/sengi/internal/storage"
	"github.com/tadjov/sengi/internal/storage/es"
	"github.com/tadjov/sengi/internal/storage/pg"
	"github.com/tadjov/sengi/internal/testcontainer"
	"github.com/tadjov/sengi/internal/types/document"
	"github.com/tadjov/sengi/internal/types/language"
)

const conformanceIndex = "conformance"

var conformanceNamespace = uuid.MustParse("6a4f0c1e-8d2b-4f3a-9e5c-7b1d2a3c4e5f")

// conformanceArticle is one fixture article; its name says what it holds.
type conformanceArticle struct {
	name        string
	title       string
	description string
	content     string
}

var conformanceCorpus = []conformanceArticle{
	{name: "climate in the title, change in the body", title: "Climate summit opens", content: "Delegates say policy must change."},
	{name: "climate alone", title: "Climate summit opens", content: "Delegates discuss policy."},
	{name: "both words in the title", title: "Premier League title race", content: "The leaders drew again."},
	{name: "one word in the title, one in the body", title: "Premier of the province resigns", content: "The league of mayors met."},
	{name: "the phrase", title: "Court rules on travel ban", content: "The ruling stands."},
	{name: "the words reversed", title: "Ban on travel lifted", content: "Airlines resume flights."},
	{name: "a word between the words", title: "Travel plans face a ban", content: "Officials explained the rules."},
	{name: "court, a swap from cuort", title: "Supreme Court nominee confirmed", content: "The vote was close."},
	{name: "count, two edits from cuort", title: "Supreme count of nominee votes", content: "Clerks tallied ballots."},
	{name: "chemical weapons, whose stems chemcial wepons cannot reach", title: "Chemical weapons attack in Syria", content: "Inspectors arrived."},
}

// The cc-news suites' templates, run on each engine over a fixture corpus, for
// what match counts cannot isolate: a word may match in any field, a
// single-field query searches only that field, a phrase is its words adjacent
// and in order, and a fuzzy word reaches a word one swap away within its
// budget but not one two edits away, and a typo that changes the stem is found
// on the unstemmed twins and missed on the stemmed fields.
func TestCommittedSuitesHonourTheirDeclaredBehaviour(t *testing.T) {
	ctx := context.Background()
	executors := conformanceEngines(ctx, t)
	cases := []struct {
		track, queryID string
		engines        []string
		matches        []string
		misses         []string
	}{
		{
			track: "fts", queryID: "kw-climate-change",
			engines: []string{"pg-gin", "paradedb", "tiger", "elasticsearch"},
			matches: []string{"climate in the title, change in the body"},
			misses:  []string{"climate alone"},
		},
		{
			track: "fts", queryID: "title-premier-league",
			engines: []string{"pg-gin", "paradedb", "tiger", "elasticsearch"},
			matches: []string{"both words in the title"},
			misses:  []string{"one word in the title, one in the body"},
		},
		{
			track: "fts", queryID: "ph-travel-ban",
			engines: []string{"pg-gin", "paradedb", "tiger", "elasticsearch"},
			matches: []string{"the phrase"},
			misses:  []string{"the words reversed", "a word between the words"},
		},
		{
			track: "fuzzy", queryID: "hard-supreme-court-nominee",
			engines: []string{"pg-fuzzy", "tiger-fuzzy", "paradedb-fuzzy", "es-fuzzy"},
			matches: []string{"court, a swap from cuort"},
			misses:  []string{"count, two edits from cuort"},
		},
		{
			track: "fuzzy", queryID: "hard-chemical-weapons",
			engines: []string{"paradedb-fuzzy-plain", "es-fuzzy-plain"},
			matches: []string{"chemical weapons, whose stems chemcial wepons cannot reach"},
		},
		{
			track: "fuzzy", queryID: "hard-chemical-weapons",
			engines: []string{"paradedb-fuzzy", "es-fuzzy"},
			misses:  []string{"chemical weapons, whose stems chemcial wepons cannot reach"},
		},
	}
	ranked := map[string]map[string]map[string][]uuid.UUID{}
	for _, track := range []string{"fts", "fuzzy"} {
		ranked[track] = runTrackSuite(ctx, t, track, executors)
	}

	for _, tc := range cases {
		for _, name := range tc.engines {
			t.Run(tc.queryID+"/"+name, func(t *testing.T) {
				got := ranked[tc.track][tc.queryID][name]
				for _, article := range tc.matches {
					assert.Contains(t, got, conformanceID(article), "%s should match %q", name, article)
				}
				for _, article := range tc.misses {
					assert.NotContains(t, got, conformanceID(article), "%s should not match %q", name, article)
				}
			})
		}
	}
}

// conformanceEngines loads the fixture corpus into each engine through its
// production loader, so every index and analyser is the one the live engines
// were built with, and returns an executor for each engine of the two suites.
func conformanceEngines(ctx context.Context, t *testing.T) map[string]engine.Executor {
	t.Helper()
	pools := map[storage.Engine]*pg.ConnectionPool{}
	for _, kind := range []storage.Engine{storage.PostgresNative, storage.ParadeDB, storage.Tiger} {
		container := testcontainer.NewPGContainerWithConfig(ctx, t, testcontainer.PGConfig{Engine: kind, Unmigrated: true})
		pool, err := pg.NewConnectionPool(ctx, pg.PoolConfig{ConnStr: container.ConnString})
		require.NoError(t, err)
		t.Cleanup(pool.Close)
		loader, err := pg.NewCorpusLoader(pool, kind)
		require.NoError(t, err)
		_, err = loader.LoadCorpus(ctx, conformanceFixture(), storage.LoadOptions{BatchSize: 100, Concurrency: 1})
		require.NoError(t, err, "load %s", kind)
		pools[kind] = pool
	}
	container := testcontainer.NewESContainer(ctx, t)
	client, err := es.NewClient(es.ClientConfig{Addresses: []string{container.Address}, IndexName: conformanceIndex})
	require.NoError(t, err)
	_, err = es.NewCorpusLoader(client).LoadCorpus(ctx, conformanceFixture(), storage.LoadOptions{BatchSize: 100, Concurrency: 1})
	require.NoError(t, err, "load elasticsearch")

	elasticsearch := engine.NewEsExecutor("elasticsearch", container.Address, conformanceIndex)
	return map[string]engine.Executor{
		"pg-gin":               engine.NewPgExecutor("pg-gin", pools[storage.PostgresNative]),
		"pg-fuzzy":             engine.NewPgExecutor("pg-fuzzy", pools[storage.PostgresNative]),
		"paradedb":             engine.NewPgExecutor("paradedb", pools[storage.ParadeDB]),
		"paradedb-fuzzy":       engine.NewPgExecutor("paradedb-fuzzy", pools[storage.ParadeDB]),
		"paradedb-fuzzy-plain": engine.NewPgExecutor("paradedb-fuzzy-plain", pools[storage.ParadeDB]),
		"tiger":                engine.NewPgExecutor("tiger", pools[storage.Tiger]),
		"tiger-fuzzy":          engine.NewPgExecutor("tiger-fuzzy", pools[storage.Tiger]),
		"elasticsearch":        elasticsearch,
		"es-fuzzy":             elasticsearch,
		"es-fuzzy-plain":       elasticsearch,
	}
}

// runTrackSuite runs the committed suite of a cc-news track through the bench
// runner on every fixture engine it has a block for, and returns the ranked ids
// by query and engine.
func runTrackSuite(ctx context.Context, t *testing.T, track string, executors map[string]engine.Executor) map[string]map[string][]uuid.UUID {
	t.Helper()
	suitePath, err := filepath.Abs(filepath.Join("..", "..", "..", "tracks", "cc-news", track, "suite.yaml"))
	require.NoError(t, err)
	engines := map[string]spec.Engine{}
	var names []string
	for _, name := range trackEngines[track] {
		engines[name] = spec.Engine{Type: engineTypes[name], Params: map[string]any{"rank_norm": "0"}}
		if engineTypes[name] == spec.EngineElasticsearch {
			engines[name] = spec.Engine{Type: spec.EngineElasticsearch}
		}
		names = append(names, name)
	}
	bs := &spec.BenchSpec{
		ID:      "conformance-" + track,
		Engines: engines,
		Jobs:    []spec.Job{{Name: track, Suite: suitePath, Engines: names}},
	}
	cfg := runner.DefaultConfig()
	cfg.WarmupRuns = 0
	cfg.Runs = 1

	result, err := runner.New(cfg).RunAll(ctx, bs, executors)
	require.NoError(t, err)

	ranked := map[string]map[string][]uuid.UUID{}
	for queryID, byEngine := range result.Jobs[0].Results {
		ranked[queryID] = map[string][]uuid.UUID{}
		for name, qr := range byEngine {
			require.NoError(t, qr.Error, "%s %s", queryID, name)
			ranked[queryID][name] = qr.RankedDocIDs
		}
	}
	return ranked
}

var trackEngines = map[string][]string{
	"fts":   {"pg-gin", "paradedb", "tiger", "elasticsearch"},
	"fuzzy": {"pg-fuzzy", "tiger-fuzzy", "paradedb-fuzzy", "paradedb-fuzzy-plain", "es-fuzzy", "es-fuzzy-plain"},
}

var engineTypes = map[string]spec.EngineType{
	"pg-gin": spec.EnginePostgres, "pg-fuzzy": spec.EnginePostgres,
	"paradedb": spec.EnginePostgres, "paradedb-fuzzy": spec.EnginePostgres,
	"tiger": spec.EnginePostgres, "tiger-fuzzy": spec.EnginePostgres,
	"paradedb-fuzzy-plain": spec.EnginePostgres,
	"elasticsearch":        spec.EngineElasticsearch, "es-fuzzy": spec.EngineElasticsearch,
	"es-fuzzy-plain": spec.EngineElasticsearch,
}

func conformanceID(name string) uuid.UUID {
	return uuid.NewSHA1(conformanceNamespace, []byte(name))
}

func conformanceFixture() storage.Corpus {
	articles := func(yield func(document.Article, error) bool) {
		for _, a := range conformanceCorpus {
			id := conformanceID(a.name)
			article := document.Article{
				ID:              id,
				URL:             "https://news.example.com/" + id.String(),
				Title:           a.title,
				Description:     a.description,
				Content:         a.content,
				Language:        language.English,
				PublisherDomain: "example.com",
			}
			if !yield(article, nil) {
				return
			}
		}
	}
	return storage.Corpus{
		Articles:  iter.Seq2[document.Article, error](articles),
		Language:  language.English,
		Canonical: storage.PackageRef{Name: "conformance", Version: "v1", ResourceHash: "sha256:" + zeroHash},
	}
}

const zeroHash = "0000000000000000000000000000000000000000000000000000000000000000"
