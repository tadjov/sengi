package spec

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tadjov/sengi/internal/bench/origin"
	"gopkg.in/yaml.v3"
)

type BenchSpec struct {
	SchemaVersion int               `yaml:"schema_version"`
	ID            string            `yaml:"id"`
	Kind          Kind              `yaml:"kind,omitempty"`
	Description   string            `yaml:"description,omitempty"`
	Defaults      Defaults          `yaml:"defaults,omitempty"`
	Judging       Judging           `yaml:"judging,omitempty"`
	Engines       map[string]Engine `yaml:"engines"`
	Metrics       MetricsConfig     `yaml:"metrics"`
	Runs          RunsConfig        `yaml:"runs"`
	Jobs          []Job             `yaml:"jobs"`
	// Comparisons are cells of different jobs tested against each other the
	// way a job tests its engine pairs.
	Comparisons []Comparison `yaml:"comparisons,omitempty"`

	// Warnings are the loader's advisories, for the CLI to print.
	Warnings []string `yaml:"-"`
}

// Kind names the search paradigm a track measures; what the track needs, such
// as an embedder, is derived from it. An omitted kind derives nothing.
type Kind string

const (
	KindFTS        Kind = "fts"
	KindStructured Kind = "structured"
	KindFuzzy      Kind = "fuzzy"
	KindSemantic   Kind = "semantic"
	KindHybrid     Kind = "hybrid"
)

// Valid reports whether k is empty (allowed — kind is optional) or one of the
// known paradigms. An unknown non-empty value is a hard error at load.
func (k Kind) Valid() bool {
	switch k {
	case "", KindFTS, KindStructured, KindFuzzy, KindSemantic, KindHybrid:
		return true
	default:
		return false
	}
}

// RequiresEmbedder reports whether the paradigm needs a live query embedder
// (EMBEDDING_BASE_URL + an embedding-capable engine). Semantic and hybrid
// queries take the reserved query_vector arg; the rest are lexical and resolve
// without one.
func (k Kind) RequiresEmbedder() bool {
	return k == KindSemantic || k == KindHybrid
}

// Defaults supply fallback values that the CLI flags can override. Lets users
// set "this track defaults to keyword judgments and pool depth 100" in one
// place instead of repeating flags.
type Defaults struct {
	PoolDepth int    `yaml:"pool_depth,omitempty"`
	Judgments string `yaml:"judgments,omitempty"` // strategy name OR path
}

// Judging is what every grader of the track's pool reads of an article.
type Judging struct {
	// ContentRunes is how many runes of an article's content a grader reads,
	// then "..."; 0 shows the whole content.
	ContentRunes int `yaml:"content_runes,omitempty"`
}

type Job struct {
	Name  string `yaml:"name"`
	Suite string `yaml:"suite"`
	// Origin keeps only the suite's queries of that origin; empty runs every query.
	Origin  origin.Origin `yaml:"origin,omitempty"`
	Engines []string      `yaml:"engines"`
}

// EngineType is the kind of system an engine runs queries against.
type EngineType string

const (
	EnginePostgres      EngineType = "postgres"
	EngineElasticsearch EngineType = "elasticsearch"
	EngineAPI           EngineType = "api"
	// EngineFusion merges the rankings of other declared engines on the client.
	EngineFusion EngineType = "fusion"
)

func (t EngineType) Valid() bool {
	switch t {
	case EnginePostgres, EngineElasticsearch, EngineAPI, EngineFusion:
		return true
	default:
		return false
	}
}

type Engine struct {
	Type       EngineType `yaml:"type"`
	Connection string     `yaml:"connection"`
	Index      string     `yaml:"index,omitempty"`
	// ConnectionSettings are GUCs pinning the operating point a postgres engine
	// is measured at, e.g. hnsw.ef_search. See docs/bench.md.
	ConnectionSettings map[string]string `yaml:"connection_settings,omitempty"`
	// Params are template defaults for every query this engine runs, overridden
	// by the query's own params. Two engines differing only in a ranking
	// argument declare it here instead of in every query block.
	//
	// Typed as map[string]any rather than suite.TemplateParams so spec keeps no
	// dependency on suite; the two are identical and convert at the call site.
	Params map[string]any `yaml:"params,omitempty"`
	// QueriesFrom names the engine whose per-query engines: block this engine
	// reuses, so an A/B arm cannot drift from the arm it is compared against.
	QueriesFrom string `yaml:"queries_from,omitempty"`
	// Fusion is set on, and only on, an engine of type fusion.
	Fusion *Fusion `yaml:"fusion,omitempty"`
}

// FusionMethod is how a fusion engine merges its legs' rankings.
type FusionMethod string

// FusionRRF is Reciprocal Rank Fusion: a doc scores the sum of
// 1 / (rank_constant + rank) over the legs that return it, rank counting from 1.
const FusionRRF FusionMethod = "rrf"

func ParseFusionMethod(s string) (FusionMethod, error) {
	if FusionMethod(s) == FusionRRF {
		return FusionRRF, nil
	}
	return "", fmt.Errorf("unknown fusion method %q (known: %s)", s, FusionRRF)
}

// Fusion runs each leg engine's own query for a suite query, one leg after the
// other, cuts each ranking to Window and merges them by Method.
type Fusion struct {
	Method       FusionMethod `yaml:"method"`
	RankConstant int          `yaml:"rank_constant"`
	Window       int          `yaml:"window"`
	Legs         []string     `yaml:"legs"`
}

// QueryBinding is how one engine reaches its queries: the engine whose
// per-query block supplies the query text, and the params that engine
// contributes as template defaults.
type QueryBinding struct {
	QuerySource string
	Params      map[string]any
	// Fusion is set for a fusion engine, which has no block of its own and
	// reads its queries through its legs.
	Fusion *Fusion
}

// QueryBinding resolves engine aliasing for the named engine. Aliasing is one
// level deep — validate rejects a chain — so this never walks a graph. An
// undeclared engine binds to itself, leaving the "unknown engine" error to the
// caller that owns it.
func (s *BenchSpec) QueryBinding(name string) QueryBinding {
	eng, ok := s.Engines[name]
	if !ok {
		return QueryBinding{QuerySource: name}
	}
	if eng.Fusion != nil {
		return QueryBinding{Fusion: eng.Fusion}
	}
	if eng.QueriesFrom != "" {
		return QueryBinding{QuerySource: eng.QueriesFrom, Params: eng.Params}
	}
	return QueryBinding{QuerySource: name, Params: eng.Params}
}

// EnginesRead are the engines whose query blocks job reads: its own, and the
// legs of each fusion engine in it, in order and without repeats.
func (s *BenchSpec) EnginesRead(job Job) []string {
	var read []string
	add := func(name string) {
		if !slices.Contains(read, name) {
			read = append(read, name)
		}
	}
	for _, name := range job.Engines {
		if fusion := s.Engines[name].Fusion; fusion != nil {
			for _, leg := range fusion.Legs {
				add(leg)
			}
			continue
		}
		add(name)
	}
	return read
}

type MetricsConfig struct {
	KValues            []int `yaml:"k_values"`
	RelevanceThreshold int   `yaml:"relevance_threshold"`
	// DuplicateGroups is the id<TAB>group file novelty nDCG counts copies by;
	// absolute once loaded. Empty scores no novelty nDCG.
	DuplicateGroups string `yaml:"duplicate_groups,omitempty"`
}

// Comparison pairs two cells of different jobs, such as one engine under two
// query constructions.
type Comparison struct {
	A JobEngine `yaml:"a"`
	B JobEngine `yaml:"b"`
}

// JobEngine is one engine within one job, written "<job>/<engine>".
type JobEngine struct {
	Job, Engine string
}

func (c JobEngine) String() string { return c.Job + "/" + c.Engine }

func (c *JobEngine) UnmarshalYAML(node *yaml.Node) error {
	var s string
	if err := node.Decode(&s); err != nil {
		return err
	}
	job, engine, ok := strings.Cut(s, "/")
	if !ok || job == "" || engine == "" {
		return fmt.Errorf("line %d: %q is not <job>/<engine>", node.Line, s)
	}
	*c = JobEngine{Job: job, Engine: engine}
	return nil
}

// DefaultQueryTimeout bounds one execution of one query when the spec sets no
// query_timeout.
const DefaultQueryTimeout = 30 * time.Second

type RunsConfig struct {
	Warmup     int `yaml:"warmup"`
	Iterations int `yaml:"iterations"`
	// QueryTimeout is the deadline of every single execution, warmup or
	// measured, on every engine type.
	QueryTimeout time.Duration `yaml:"query_timeout"`
}
