package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/tadjov/sengi/internal/bench/dialect"
	"github.com/tadjov/sengi/internal/bench/engine"
	"github.com/tadjov/sengi/internal/bench/runner"
	"github.com/tadjov/sengi/internal/bench/spec"
	"github.com/tadjov/sengi/internal/bench/suite"
	"github.com/tadjov/sengi/internal/cli"
)

// limitParam is the param the Postgres templates cap their ranking with. Bound
// to NULL it reads as LIMIT ALL, so the statement returns its whole match set.
const limitParam = "limit"

// matchCountInput is what counting a track's matches needs: the jobs, their
// suites and an executor per engine.
type matchCountInput struct {
	spec      *spec.BenchSpec
	suites    map[string]*suite.LoadedSuite
	executors map[string]engine.Executor
	bindings  map[string]spec.QueryBinding
	dialects  map[string]dialect.Dialect
	timeout   time.Duration
}

// matchCountTable is one job's match counts: every query by each of the
// job's engines that has a match set to count.
type matchCountTable struct {
	job        string
	engines    []string
	notCounted []string
	rows       []matchCountRow
}

type matchCountRow struct {
	queryID   string
	behaviour string
	counts    map[string]matchCount
}

type matchCount struct {
	matches int64
	err     error
}

// countMatches counts, for every query of every job, the documents each
// engine's statement matches. An engine is left out when it ranks the corpus
// rather than matching part of it (a vector or fusion engine), or when its
// statement cannot return more than one page.
func countMatches(ctx context.Context, in matchCountInput) ([]matchCountTable, error) {
	counted := map[string]matchCount{}
	tables := make([]matchCountTable, 0, len(in.spec.Jobs))
	for _, job := range in.spec.Jobs {
		loaded := in.suites[job.Suite]
		table := matchCountTable{job: job.Name}
		for _, name := range job.Engines {
			if reason := uncountable(in, loaded, name); reason != "" {
				table.notCounted = append(table.notCounted, name+" ("+reason+")")
				continue
			}
			table.engines = append(table.engines, name)
		}
		if len(table.engines) == 0 {
			continue
		}
		for _, q := range loaded.QueriesOf(job.Origin) {
			row := matchCountRow{queryID: q.ID, behaviour: behaviourSummary(q.Behaviour), counts: map[string]matchCount{}}
			for _, name := range table.engines {
				key := job.Suite + "\x00" + q.ID + "\x00" + name
				if _, done := counted[key]; !done {
					counted[key] = countOne(ctx, in, loaded, q, name)
					if err := ctx.Err(); err != nil {
						return nil, err
					}
				}
				row.counts[name] = counted[key]
			}
			table.rows = append(table.rows, row)
		}
		tables = append(tables, table)
	}
	return tables, nil
}

// uncountable says why an engine has no match set to count, or "" when it has.
func uncountable(in matchCountInput, loaded *suite.LoadedSuite, name string) string {
	binding := in.bindings[name]
	if binding.Fusion != nil {
		return "fuses other engines' rankings"
	}
	if _, ok := in.executors[name].(engine.MatchCounter); !ok {
		return "its executor cannot count"
	}
	blocks, err := loaded.Blocks(binding.QuerySource, binding.Params)
	if err != nil {
		return err.Error()
	}
	for _, block := range blocks {
		if slices.Contains(block.Args, suite.QueryVectorArg) {
			return "ranks by the query vector"
		}
		if in.spec.Engines[name].Type == spec.EnginePostgres && !slices.Contains(block.Args, limitParam) {
			return fmt.Sprintf("query %s takes no %s arg, so its count stops at the page", block.QueryID, limitParam)
		}
	}
	return ""
}

func countOne(ctx context.Context, in matchCountInput, loaded *suite.LoadedSuite, q suite.Query, name string) matchCount {
	unbounded := withoutLimit(q, in.bindings[name].QuerySource)
	request, err := runner.BuildRequest(runner.RequestInput{
		Engine:   name,
		Query:    &unbounded,
		Track:    in.spec.ID,
		Suite:    loaded,
		Bindings: in.bindings,
		Dialects: in.dialects,
	})
	if err != nil {
		return matchCount{err: err}
	}
	countCtx, cancel := context.WithTimeout(ctx, in.timeout)
	defer cancel()
	matches, err := in.executors[name].(engine.MatchCounter).CountMatches(countCtx, request)
	return matchCount{matches: matches, err: err}
}

// withoutLimit binds the block's limit to NULL, which overrides the engine's
// default as any of the query's own params does.
func withoutLimit(q suite.Query, querySource string) suite.Query {
	block, ok := q.Engines[querySource]
	if !ok {
		return q
	}
	block.Params = maps.Clone(block.Params)
	if block.Params == nil {
		block.Params = suite.TemplateParams{}
	}
	block.Params[limitParam] = nil
	q.Engines = maps.Clone(q.Engines)
	q.Engines[querySource] = block
	return q
}

// behaviourSummary reads a behaviour as its scalar settings, key=value in key
// order, with each nested setting but the field boosts named by its key.
func behaviourSummary(behaviour map[string]any) string {
	parts := make([]string, 0, len(behaviour))
	for _, key := range slices.Sorted(maps.Keys(behaviour)) {
		switch value := behaviour[key].(type) {
		case map[string]any:
			if key != "fields" {
				parts = append(parts, key)
			}
		default:
			parts = append(parts, fmt.Sprintf("%s=%v", key, value))
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, " ")
}

func printMatchCounts(w io.Writer, tables []matchCountTable) {
	for _, table := range tables {
		fmt.Fprintln(w)
		fmt.Fprintln(w, cli.Strong.Sprint("Match counts: "+table.job))
		tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		header := append(append([]string{"QUERY", "BEHAVIOUR"}, table.engines...), "EQUAL")
		fmt.Fprintln(tw, strings.Join(header, "\t"))
		var failures []string
		for _, row := range table.rows {
			cells := []string{row.queryID, row.behaviour}
			for _, name := range table.engines {
				count := row.counts[name]
				if count.err != nil {
					cells = append(cells, "error")
					failures = append(failures, fmt.Sprintf("%s %s: %s", row.queryID, name, truncate(countError(count.err), 160)))
					continue
				}
				cells = append(cells, strconv.FormatInt(count.matches, 10))
			}
			cells = append(cells, row.verdict(table.engines))
			fmt.Fprintln(tw, strings.Join(cells, "\t"))
		}
		tw.Flush()
		if len(table.notCounted) > 0 {
			fmt.Fprintln(w, "Not counted: "+strings.Join(table.notCounted, ", "))
		}
		for _, failure := range failures {
			cli.Warn(w, failure)
		}
	}
}

// verdict is yes when every engine counted the same matches, no when two
// differ, and ? when a count failed.
func (r matchCountRow) verdict(engines []string) string {
	first := r.counts[engines[0]]
	for _, name := range engines {
		count := r.counts[name]
		if count.err != nil {
			return "?"
		}
		if count.matches != first.matches {
			return "no"
		}
	}
	return "yes"
}

func countError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "count timed out"
	}
	return err.Error()
}
