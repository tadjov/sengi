package judgment

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/tadjov/sengi/internal/bench/artifact"
	"github.com/tadjov/sengi/internal/bench/meta"
	"github.com/tadjov/sengi/internal/bench/pool"
	"github.com/tadjov/sengi/internal/bench/version"
	"gopkg.in/yaml.v3"
)

// WriteFile stamps schema_version and the grade counts and replaces path atomically.
func WriteFile(jf *File, path string) error {
	jf.SchemaVersion = version.SchemaVersion
	graded, unjudged := jf.GradeCounts()
	jf.Meta.GradedCount, jf.Meta.UnjudgedCount = &graded, &unjudged
	data, err := yaml.Marshal(jf)
	if err != nil {
		return fmt.Errorf("marshal judgment file: %w", err)
	}
	return artifact.WriteAtomic(path, data)
}

func ReadFile(path string) (*File, error) {
	return artifact.ReadYAML(path, "annotations", func(jf File) int { return jf.SchemaVersion })
}

// ReadFileIfExists returns (nil, nil) when the file is missing.
func ReadFileIfExists(path string) (*File, error) {
	jf, err := ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return jf, err
}

// IncrementalWriter rewrites the file after every query, so an interrupted run
// can be resumed, and records the run as a session of the file. Pass Append
// as the Runner's Sink and write the finished file with Finish.
type IncrementalWriter struct {
	Path string
	// CLIVersion is what the judge's CLI reported, recorded on the session.
	CLIVersion string

	stamp     meta.Meta
	current   File
	startedAt time.Time
	// seeded holds the grades the file had before this session.
	seeded map[string]map[uuid.UUID]int
}

// NewIncrementalWriter writes stamp as the meta block of every flush, so an
// interrupted run's file names its grader for the resume guard. A resumed
// run passes the file's earlier sessions in stamp.Sessions.
func NewIncrementalWriter(path string, stamp meta.Meta) *IncrementalWriter {
	return &IncrementalWriter{
		Path:      path,
		stamp:     stamp,
		current:   File{Queries: []Entry{}},
		startedAt: time.Now().UTC().Truncate(time.Second),
	}
}

// Seed starts the writer from prior's queries still in pf, so every flush keeps them until the run reaches each.
// It drops prior's meta; a nil prior seeds nothing.
func (w *IncrementalWriter) Seed(prior *File, pf *pool.PoolFile) {
	w.current = File{Queries: []Entry{}}
	w.seeded = indexExisting(prior)
	if prior == nil {
		return
	}
	byQuery := make(map[string]Entry, len(prior.Queries))
	for _, qe := range prior.Queries {
		byQuery[qe.QueryID] = qe
	}
	for _, entry := range pf.Queries {
		if qe, ok := byQuery[entry.QueryID]; ok {
			w.current.Queries = append(w.current.Queries, qe)
		}
	}
}

// Append adds or replaces a query's entry and rewrites the file.
func (w *IncrementalWriter) Append(entry Entry) error {
	for i, qe := range w.current.Queries {
		if qe.QueryID == entry.QueryID {
			w.current.Queries[i] = entry
			return w.flush()
		}
	}
	w.current.Queries = append(w.current.Queries, entry)
	return w.flush()
}

// Finish replaces the file with final's queries and gives final the meta
// block it wrote.
func (w *IncrementalWriter) Finish(final *File) error {
	w.current.Queries = final.Queries
	if err := w.flush(); err != nil {
		return err
	}
	final.SchemaVersion, final.Meta = w.current.SchemaVersion, w.current.Meta
	return nil
}

func (w *IncrementalWriter) flush() error {
	w.current.Meta = w.stamp
	w.current.Meta.Sessions = append(slices.Clone(w.stamp.Sessions), meta.Session{
		StartedAt:  w.startedAt,
		EndedAt:    time.Now().UTC().Truncate(time.Second),
		CLIVersion: w.CLIVersion,
		Grades:     w.gradesAdded(),
	})
	return WriteFile(&w.current, w.Path)
}

// gradesAdded counts the grades the file holds that it did not when seeded.
func (w *IncrementalWriter) gradesAdded() int {
	added := 0
	for _, qe := range w.current.Queries {
		for _, d := range qe.Docs {
			if prior, ok := w.seeded[qe.QueryID][d.DocID]; d.Grade >= 0 && (!ok || prior < 0) {
				added++
			}
		}
	}
	return added
}
