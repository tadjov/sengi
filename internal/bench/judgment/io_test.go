package judgment

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tadjov/sengi/internal/bench/meta"
	"github.com/tadjov/sengi/internal/bench/pool"
)

func TestWriteAtomic_NoLeftoverTempOnSuccess(t *testing.T) {
	dir := t.TempDir()
	jf := &File{
		Meta:    meta.Meta{Judge: &meta.Judge{Strategy: "x"}},
		Queries: []Entry{{QueryID: "q"}},
	}
	path := filepath.Join(dir, "ann.yaml")

	require.NoError(t, WriteFile(jf, path))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, e := range entries {
		assert.NotContains(t, e.Name(), ".bench-")
		assert.NotContains(t, e.Name(), ".tmp")
	}
}

func TestReadFileIfExists_MissingReturnsNil(t *testing.T) {
	jf, err := ReadFileIfExists(filepath.Join(t.TempDir(), "nope.yaml"))
	require.NoError(t, err)
	assert.Nil(t, jf)
}

func TestIncrementalWriter_AppendFlushesEachQuery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ann.yaml")
	w := NewIncrementalWriter(path, meta.Meta{Judge: &meta.Judge{Strategy: "test-strat"}})

	docID := uuid.New()
	err := w.Append(Entry{
		QueryID: "q1",
		Docs:    []GradedDoc{{DocID: docID, Grade: 2}},
	})
	require.NoError(t, err)

	jf, err := ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "test-strat", jf.Judge().Strategy)
	require.Len(t, jf.Queries, 1)
	assert.Equal(t, 2, jf.Queries[0].Docs[0].Grade)

	// Append another query; existing one persists.
	err = w.Append(Entry{
		QueryID: "q2",
		Docs:    []GradedDoc{{DocID: uuid.New(), Grade: 3}},
	})
	require.NoError(t, err)
	jf, err = ReadFile(path)
	require.NoError(t, err)
	assert.Len(t, jf.Queries, 2)
}

func TestIncrementalWriter_AppendReplacesSameQuery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ann.yaml")
	w := NewIncrementalWriter(path, meta.Meta{Judge: &meta.Judge{Strategy: "test"}})

	id := uuid.New()
	require.NoError(t, w.Append(Entry{
		QueryID: "q1",
		Docs:    []GradedDoc{{DocID: id, Grade: 0}},
	}))
	require.NoError(t, w.Append(Entry{
		QueryID: "q1",
		Docs:    []GradedDoc{{DocID: id, Grade: 3}},
	}))

	jf, err := ReadFile(path)
	require.NoError(t, err)
	require.Len(t, jf.Queries, 1)
	assert.Equal(t, 3, jf.Queries[0].Docs[0].Grade, "second Append should overwrite same QueryID")
}

// Grade counts describe a judgment set; pools share the meta block but have
// nothing to count.
func TestGradeCounts_StayOffPoolFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pool.yaml")
	pf := &pool.PoolFile{Meta: meta.New("pool"), Queries: []pool.PoolEntry{{QueryID: "q1", Docs: []pool.PooledDoc{{DocID: uuid.New()}}}}}

	require.NoError(t, pool.WritePoolFile(pf, path))

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "graded_count")
	assert.NotContains(t, string(raw), "unjudged_count")
}

// An interrupted run leaves only intermediate flushes behind, so each must carry
// the caller's meta for a later resume to check it.
func TestIncrementalWriter_StampsMetaOnEveryFlush(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ann.yaml")
	prior := &File{
		Meta:    meta.Meta{Judge: &meta.Judge{Strategy: "test"}, PoolRef: "old-pool.yaml"},
		Queries: []Entry{{QueryID: "q1", Docs: []GradedDoc{{DocID: uuid.New(), Grade: 2}}}},
	}
	stamp := meta.Meta{Judge: &meta.Judge{Strategy: "test"}, PoolRef: "pool.yaml"}

	w := NewIncrementalWriter(path, stamp)
	w.Seed(prior, poolOf("q1", "q2"))
	require.NoError(t, w.Append(Entry{QueryID: "q2"}))

	jf, err := ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "pool.yaml", jf.Meta.PoolRef)
	assert.Equal(t, stamp.Judge, jf.Meta.Judge)
	assert.Len(t, jf.Queries, 2, "the prior query survives the stamp")
}

func TestIncrementalWriter_StampsMetaOnFirstFlush(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ann.yaml")

	w := NewIncrementalWriter(path, meta.Meta{Judge: &meta.Judge{Strategy: "test"}, PoolRef: "pool.yaml"})
	require.NoError(t, w.Append(Entry{QueryID: "q1"}))

	jf, err := ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "pool.yaml", jf.Meta.PoolRef)
}

// A file left behind by an interrupted run must say how much of it is unjudged.
func TestIncrementalWriter_FlushRecordsGradeCounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ann.yaml")
	w := NewIncrementalWriter(path, meta.Meta{Judge: &meta.Judge{Strategy: "test"}})

	require.NoError(t, w.Append(Entry{QueryID: "q1", Docs: []GradedDoc{
		{DocID: uuid.New(), Grade: GradeRelevant},
		{DocID: uuid.New(), Grade: GradeUnjudged},
	}}))

	jf, err := ReadFile(path)
	require.NoError(t, err)
	require.NotNil(t, jf.Meta.GradedCount)
	require.NotNil(t, jf.Meta.UnjudgedCount)
	assert.Equal(t, 1, *jf.Meta.GradedCount)
	assert.Equal(t, 1, *jf.Meta.UnjudgedCount)
}

func fileWithGrades(grades ...int) *File {
	docs := make([]GradedDoc, len(grades))
	for i, g := range grades {
		docs[i] = GradedDoc{DocID: uuid.New(), Grade: g}
	}
	return &File{Meta: meta.Meta{Judge: &meta.Judge{Strategy: "test"}}, Queries: []Entry{{QueryID: "q1", Docs: docs}}}
}

// A file in which every grade failed must still say so: an absent count reads
// the same as a file that was never counted.
func TestWriteFile_RecordsCountsWhenNothingWasGraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ann.yaml")

	require.NoError(t, WriteFile(fileWithGrades(GradeUnjudged, GradeUnjudged), path))

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "graded_count: 0")
	assert.Contains(t, string(raw), "unjudged_count: 2")
}

func TestWriteFile_RecordsZeroUnjudged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ann.yaml")

	require.NoError(t, WriteFile(fileWithGrades(GradeRelevant), path))

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "unjudged_count: 0")
}

func poolOf(queryIDs ...string) *pool.PoolFile {
	pf := &pool.PoolFile{}
	for _, id := range queryIDs {
		pf.Queries = append(pf.Queries, pool.PoolEntry{QueryID: id})
	}
	return pf
}

// A query that has left the pool is no longer judged, so an interrupted resume
// must not carry it into a file stamped and counted as this run's.
func TestIncrementalWriter_SeedDropsQueriesThatLeftThePool(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ann.yaml")
	prior := &File{
		Meta: meta.Meta{Judge: &meta.Judge{Strategy: "test"}},
		Queries: []Entry{
			{QueryID: "q1", Docs: []GradedDoc{{DocID: uuid.New(), Grade: 2}}},
			{QueryID: "q-gone", Docs: []GradedDoc{{DocID: uuid.New(), Grade: GradeUnjudged}}},
		},
	}

	w := NewIncrementalWriter(path, meta.Meta{Judge: &meta.Judge{Strategy: "test"}})
	w.Seed(prior, poolOf("q1", "q2"))
	require.NoError(t, w.Append(Entry{QueryID: "q2"}))

	jf, err := ReadFile(path)
	require.NoError(t, err)
	var ids []string
	for _, qe := range jf.Queries {
		ids = append(ids, qe.QueryID)
	}
	assert.ElementsMatch(t, []string{"q1", "q2"}, ids)
}

func TestReadFile_KeepsGradeZeroAndRejectsAMissingGrade(t *testing.T) {
	notRelevant, unjudged, highly := uuid.New(), uuid.New(), uuid.New()
	written := &File{
		SchemaVersion: 1,
		Meta:          meta.Meta{Judge: &meta.Judge{Strategy: "manual"}},
		Queries: []Entry{
			{QueryID: "q1", Docs: []GradedDoc{{DocID: notRelevant, Grade: GradeNotRelev}, {DocID: unjudged, Grade: GradeUnjudged}}},
			{QueryID: "q2", Docs: []GradedDoc{{DocID: highly, Grade: GradeHighly}}},
		},
	}
	path := filepath.Join(t.TempDir(), "annotations.manual.yaml")
	require.NoError(t, WriteFile(written, path))

	read, err := ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, written.Queries, read.Queries)

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	gradeLine := regexp.MustCompile(`(doc_id: ` + notRelevant.String() + `\n)\s*grade: 0\n`)
	require.Regexp(t, gradeLine, string(raw))
	require.NoError(t, os.WriteFile(path, gradeLine.ReplaceAll(raw, []byte("$1")), 0o644))

	_, err = ReadFile(path)
	require.Error(t, err)
	assert.ErrorContains(t, err, "q1")
	assert.ErrorContains(t, err, notRelevant.String())
}

// A judgment set graded over several runs mixes days, so the file says which
// run added how many grades, and under which CLI.
func TestIncrementalWriter_RecordsEachSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ann.yaml")
	judge := meta.Meta{Judge: &meta.Judge{Strategy: "test"}}
	first, second, third := uuid.New(), uuid.New(), uuid.New()

	w := NewIncrementalWriter(path, judge)
	w.CLIVersion = "codex-cli 0.146.0"
	require.NoError(t, w.Append(Entry{QueryID: "q1", Docs: []GradedDoc{
		{DocID: first, Grade: GradeRelevant},
		{DocID: second, Grade: GradeUnjudged},
		{DocID: third, Grade: GradeUnjudged},
	}}))
	interrupted, err := ReadFile(path)
	require.NoError(t, err)
	require.Len(t, interrupted.Meta.Sessions, 1, "an interrupted run's file already holds its session")

	resumedStamp := judge
	resumedStamp.Sessions = interrupted.Meta.Sessions
	resumed := NewIncrementalWriter(path, resumedStamp)
	resumed.CLIVersion = "codex-cli 0.147.0"
	resumed.Seed(interrupted, poolOf("q1", "q2"))
	require.NoError(t, resumed.Append(Entry{QueryID: "q1", Docs: []GradedDoc{
		{DocID: first, Grade: GradeRelevant},
		{DocID: second, Grade: GradeNotRelev},
		{DocID: third, Grade: GradeUnjudged},
	}}))
	final := &File{Queries: []Entry{
		{QueryID: "q1", Docs: []GradedDoc{
			{DocID: first, Grade: GradeRelevant},
			{DocID: second, Grade: GradeNotRelev},
			{DocID: third, Grade: GradeUnjudged},
		}},
		{QueryID: "q2", Docs: []GradedDoc{{DocID: uuid.New(), Grade: GradeHighly}}},
	}}
	require.NoError(t, resumed.Finish(final))

	jf, err := ReadFile(path)
	require.NoError(t, err)
	require.Len(t, jf.Meta.Sessions, 2)
	assert.Equal(t, jf.Meta.Sessions, final.Meta.Sessions, "the caller's file carries what was written")
	earlier, later := jf.Meta.Sessions[0], jf.Meta.Sessions[1]
	assert.Equal(t, "codex-cli 0.146.0", earlier.CLIVersion)
	assert.Equal(t, 1, earlier.Grades)
	assert.Equal(t, "codex-cli 0.147.0", later.CLIVersion)
	assert.Equal(t, 2, later.Grades, "the grade the first session wrote is not counted again")
	for _, session := range jf.Meta.Sessions {
		assert.False(t, session.StartedAt.IsZero())
		assert.False(t, session.EndedAt.Before(session.StartedAt))
	}
	assert.False(t, later.StartedAt.Before(earlier.StartedAt))
}

func TestIncrementalWriter_SessionOfAJudgeWithoutACLINamesNoVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ann.yaml")
	w := NewIncrementalWriter(path, meta.Meta{Judge: &meta.Judge{Strategy: "bm25"}})

	require.NoError(t, w.Finish(fileWithGrades(GradeRelevant, GradeNotRelev)))

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "cli_version")
	jf, err := ReadFile(path)
	require.NoError(t, err)
	require.Len(t, jf.Meta.Sessions, 1)
	assert.Equal(t, 2, jf.Meta.Sessions[0].Grades)
}
