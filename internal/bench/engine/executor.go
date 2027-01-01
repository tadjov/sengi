package engine

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/tadjov/sengi/internal/bench/spec"
)

// Request is one suite query as an engine receives it.
type Request struct {
	// Query is SQL, a Query DSL body, or an API request descriptor.
	Query string
	// Args are the values behind a Postgres statement's $1 … $n, in order.
	Args []any
	// SearchTemplateID names a stored search template to run with Params in
	// place of Query. Set only for an executor that stores templates.
	SearchTemplateID string
	Params           map[string]any
	// Legs are a fusion engine's requests to its leg engines, in leg order.
	Legs []LegRequest
	// Fusion is a fusion engine's merge settings.
	Fusion *spec.Fusion
}

// LegRequest is the request one leg engine of a fusion engine receives.
type LegRequest struct {
	Engine  string
	Request Request
}

// SearchTemplate is a suite template stored on the engine under ID.
type SearchTemplate struct {
	ID     string
	Source string
}

// SearchTemplateRegistrar is an optional capability for engines that render
// suite templates themselves: each template is stored before any query runs it.
type SearchTemplateRegistrar interface {
	RegisterSearchTemplate(ctx context.Context, template SearchTemplate) error
}

// SearchTemplateID is the id a suite template is stored under. Stored templates
// outlive a run and are shared by every track on the cluster, so the track
// keeps two tracks' templates of the same name apart.
func SearchTemplateID(track, template string) string {
	return track + "-" + template
}

type Executor interface {
	Execute(ctx context.Context, req Request) (*Execution, error)
}

// Validator is an optional capability for executors that can syntactically
// validate a query without executing it. PG uses EXPLAIN, ES uses
// _validate/query, API parses the request descriptor. The CLI's `validate`
// subcommand uses this to fail fast on broken queries before a real run.
type Validator interface {
	Validate(ctx context.Context, req Request) error
}

// MatchCounter is an optional capability for executors that can count every
// document a request matches, rather than the ranked page it returns. A
// Postgres statement returns all of them only when its limit arg is NULL.
type MatchCounter interface {
	CountMatches(ctx context.Context, req Request) (int64, error)
}

// ErrNotCountable reports a request whose ranking has no match set, such as a
// nearest-neighbour search.
var ErrNotCountable = errors.New("request has no match set to count")

// CorpusCounter is an optional capability for executors that can report it.
type CorpusCounter interface {
	CorpusCount(ctx context.Context) (int64, error)
}

type Execution struct {
	RankedDocIDs  []uuid.UUID
	CorpusMatches *int64 // nil when the engine cannot report one
	Latency       time.Duration
	// ServerTime is the engine's own search time, without transport; nil when it reports none.
	ServerTime *time.Duration
}

var (
	_ Executor  = (*PgExecutor)(nil)
	_ Executor  = (*EsExecutor)(nil)
	_ Executor  = (*APIExecutor)(nil)
	_ Executor  = (*FusionExecutor)(nil)
	_ Validator = (*PgExecutor)(nil)
	_ Validator = (*EsExecutor)(nil)
	_ Validator = (*APIExecutor)(nil)
	_ Validator = (*FusionExecutor)(nil)

	_ SearchTemplateRegistrar = (*EsExecutor)(nil)

	_ MatchCounter = (*PgExecutor)(nil)
	_ MatchCounter = (*EsExecutor)(nil)
)
