package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/bench/judgment"
	"github.com/tadjov/sengi/internal/bench/meta"
	"github.com/tadjov/sengi/internal/bench/pool"
	"github.com/tadjov/sengi/internal/bench/suite"
	"github.com/tadjov/sengi/internal/storage"
	"github.com/tadjov/sengi/internal/types/document"
)

const retrievingEngine = "engine-zeta-retriever"

// gradeFixture is a track of queries × docs pairs plus a bm25 judge file for that pool.
type gradeFixture struct {
	track    string
	articles articleStore
	pool     *pool.PoolFile
	byTitle  map[string]pairKey
}

func newGradeFixture(t *testing.T, queries, docsPerQuery int) *gradeFixture {
	t.Helper()
	track := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(track, "trec"), 0o755))
	writeJudgingSpec(t, track, fixtureContentRunes)

	fx := &gradeFixture{track: track, articles: articleStore{}, byTitle: map[string]pairKey{}}
	fx.pool = &pool.PoolFile{Meta: meta.New("pool")}
	suiteQueries := make([]suiteQuery, 0, queries)
	for q := range queries {
		entry := pool.PoolEntry{
			QueryID:   fmt.Sprintf("q%02d", q),
			QueryText: fmt.Sprintf("query text %02d", q),
			QueryDesc: fmt.Sprintf("query intent %02d", q),
		}
		suiteQueries = append(suiteQueries, suiteQuery{id: entry.QueryID, narrative: fmt.Sprintf("query narrative %02d", q)})
		for d := range docsPerQuery {
			id := uuid.New()
			title := fmt.Sprintf("Story %s-%03d.", entry.QueryID, d)
			fx.articles[id] = document.Article{ID: id, Title: title}
			fx.byTitle[title] = pairKey{queryID: entry.QueryID, docID: id}
			entry.Docs = append(entry.Docs, pool.PooledDoc{DocID: id, Sources: []string{retrievingEngine}})
		}
		fx.pool.Queries = append(fx.pool.Queries, entry)
	}
	writeSuite(t, track, suiteQueries...)
	require.NoError(t, pool.WritePoolFile(fx.pool, filepath.Join(track, "trec", "pool.yaml")))
	fx.writeJudge(t, func(int) int { return judgment.GradeRelevant })
	return fx
}

// writeJudge grades the n-th pooled pair, in pool order, gradeOf(n).
func (fx *gradeFixture) writeJudge(t *testing.T, gradeOf func(n int) int) {
	t.Helper()
	judge := judgment.NewBM25Strategy().Describe()
	jf := &judgment.File{Meta: meta.Meta{Judge: &judge, PoolRunID: fx.pool.Meta.RunID}}
	n := 0
	for _, entry := range fx.pool.Queries {
		graded := judgment.Entry{QueryID: entry.QueryID}
		for _, doc := range entry.Docs {
			graded.Docs = append(graded.Docs, judgment.GradedDoc{DocID: doc.DocID, Grade: gradeOf(n)})
			n++
		}
		jf.Queries = append(jf.Queries, graded)
	}
	require.NoError(t, judgment.WriteFile(jf, filepath.Join(fx.track, "trec", "annotations.bm25.yaml")))
}

func (fx *gradeFixture) judgeGrades(t *testing.T) map[pairKey]int {
	t.Helper()
	return gradesOf(t, filepath.Join(fx.track, "trec", "annotations.bm25.yaml"))
}

func (fx *gradeFixture) handGrades(t *testing.T) map[pairKey]int {
	t.Helper()
	return gradesOf(t, filepath.Join(fx.track, "trec", "annotations.manual.yaml"))
}

func gradesOf(t *testing.T, path string) map[pairKey]int {
	t.Helper()
	jf, err := judgment.ReadFile(path)
	require.NoError(t, err)
	grades := map[pairKey]int{}
	for _, qe := range jf.Queries {
		for _, d := range qe.Docs {
			grades[pairKey{queryID: qe.QueryID, docID: d.DocID}] = d.Grade
		}
	}
	return grades
}

func (fx *gradeFixture) grade(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	return fx.gradeWithReader(t, fx.articles, stdin, args...)
}

func (fx *gradeFixture) gradeWithReader(t *testing.T, reader storage.Reader, stdin string, args ...string) (string, error) {
	t.Helper()
	cmd := newGradeCmdWithReader(func(*cobra.Command, string) (storage.Reader, error) { return reader, nil })
	var out bytes.Buffer
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{fx.track, "--against", "bm25"}, args...))
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

// shown lists the displayed pairs in first-seen order.
func (fx *gradeFixture) shown(output string) []pairKey {
	type sighting struct {
		at   int
		pair pairKey
	}
	var seen []sighting
	for title, pair := range fx.byTitle {
		if at := strings.Index(output, title); at >= 0 {
			seen = append(seen, sighting{at: at, pair: pair})
		}
	}
	slices.SortFunc(seen, func(a, b sighting) int { return a.at - b.at })
	pairs := make([]pairKey, len(seen))
	for i, s := range seen {
		pairs[i] = s.pair
	}
	return pairs
}

func skipAll() string { return strings.Repeat("s\n", 500) }

func TestGrade_ScriptedSessionSavesGradesAndARerunResumesAtTheFirstUngradedPair(t *testing.T) {
	fx := newGradeFixture(t, 2, 3)

	out, err := fx.grade(t, "2\n3\nu\n1\ns\nq\n")
	require.NoError(t, err)

	shown := fx.shown(out)
	require.Len(t, shown, 4)
	got := fx.handGrades(t)
	assert.Equal(t, judgment.GradeRelevant, got[shown[0]])
	assert.Equal(t, judgment.GradeMarginally, got[shown[1]])
	assert.Equal(t, judgment.GradeUnjudged, got[shown[2]])
	assert.Equal(t, judgment.GradeUnjudged, got[shown[3]])

	rerun, err := fx.grade(t, "q\n")
	require.NoError(t, err)
	assert.Equal(t, []pairKey{shown[2]}, fx.shown(rerun))
}

func TestGrade_UndoReturnsTheLastGradeToUnjudged(t *testing.T) {
	fx := newGradeFixture(t, 1, 3)

	out, err := fx.grade(t, "2\nu\nq\n")
	require.NoError(t, err)

	assert.Equal(t, judgment.GradeUnjudged, fx.handGrades(t)[fx.shown(out)[0]])
}

func TestGrade_EndOfInputEndsTheSessionWithGradesSaved(t *testing.T) {
	fx := newGradeFixture(t, 1, 3)

	out, err := fx.grade(t, "3\n")

	require.NoError(t, err)
	assert.Equal(t, judgment.GradeHighly, fx.handGrades(t)[fx.shown(out)[0]])
}

func TestGrade_UnknownAnswerRepromptsForTheSamePair(t *testing.T) {
	fx := newGradeFixture(t, 1, 3)

	out, err := fx.grade(t, "7\nyes\nu\n0\nq\n")
	require.NoError(t, err)

	shown := fx.shown(out)
	require.Len(t, shown, 2)
	got := fx.handGrades(t)
	assert.Equal(t, judgment.GradeNotRelev, got[shown[0]])
	assert.Equal(t, judgment.GradeUnjudged, got[shown[1]])
}

// failingStore stops serving after the first article, like a store lost mid-session.
type failingStore struct {
	articleStore
	served int
}

func (s *failingStore) GetByIDs(ctx context.Context, ids []uuid.UUID) ([]document.Article, error) {
	if s.served > 0 {
		return nil, errors.New("connection lost")
	}
	s.served++
	return s.articleStore.GetByIDs(ctx, ids)
}

func TestGrade_GradeIsSavedBeforeTheNextPairShows(t *testing.T) {
	fx := newGradeFixture(t, 1, 3)

	out, err := fx.gradeWithReader(t, &failingStore{articleStore: fx.articles}, "3\n2\n")

	require.Error(t, err)
	shown := fx.shown(out)
	require.Len(t, shown, 1)
	assert.Equal(t, judgment.GradeHighly, fx.handGrades(t)[shown[0]])
}

func TestGrade_PairsOfOneQueryAreShownTogether(t *testing.T) {
	fx := newGradeFixture(t, 3, 4)

	out, err := fx.grade(t, skipAll())
	require.NoError(t, err)

	var queryRuns []string
	for _, pair := range fx.shown(out) {
		if len(queryRuns) == 0 || queryRuns[len(queryRuns)-1] != pair.queryID {
			queryRuns = append(queryRuns, pair.queryID)
		}
	}
	assert.ElementsMatch(t, []string{"q00", "q01", "q02"}, queryRuns)
}

func TestGrade_ScreenShowsTheQueryAndTheArticle(t *testing.T) {
	fx := newGradeFixture(t, 1, 1)
	fx.pool.Queries[0].Filters = suite.Filters{
		PublisherDomain: "example.org",
		PublishedAfter:  time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC),
		PublishedBefore: time.Date(2024, 4, 1, 12, 30, 0, 0, time.UTC),
	}
	require.NoError(t, pool.WritePoolFile(fx.pool, filepath.Join(fx.track, "trec", "pool.yaml")))
	fx.writeJudge(t, func(int) int { return judgment.GradeRelevant })
	for id, a := range fx.articles {
		a.Description = "Ministers met in Geneva."
		a.PublishedAt = time.Date(2024, 3, 5, 9, 0, 0, 0, time.UTC)
		a.PublisherDomain = "example.org"
		a.Metadata.PublisherName = "Example Times"
		a.Content = strings.Repeat("a", fixtureContentRunes) + "TAIL"
		fx.articles[id] = a
	}

	out, err := fx.grade(t, "q\n")
	require.NoError(t, err)

	for _, want := range []string{
		"query text 00",
		"query description: query intent 00",
		"publisher_domain=example.org",
		"published_after=2024-03-01",
		"published_before=2024-04-01T12:30:00Z",
		"Story q00-000.",
		"Example Times (example.org)",
		"2024-03-05",
		"Ministers met in Geneva.",
		strings.Repeat("a", fixtureContentRunes),
	} {
		assert.Contains(t, out, want)
	}
	assert.NotContains(t, out, "TAIL")
	assert.Less(t, strings.Index(out, "query text 00"), strings.Index(out, "query intent 00"),
		"the hand grader reads the query the judge grades before its description")
}

func TestGrade_ScreenShowsTheNarrativeTheJudgesGradeAgainstAfterTheQuery(t *testing.T) {
	fx := newGradeFixture(t, 1, 1)

	out, err := fx.grade(t, "q\n")

	require.NoError(t, err)
	assert.Regexp(t, `narrative:\s+query narrative 00\n`, out)
	assert.Less(t, strings.Index(out, "query text 00"), strings.Index(out, "query narrative 00"))
}

// The cut counts the same runes the LLM and jev judges read, whitespace
// included, and only then joins the excerpt onto one line.
func TestGrade_ScreenShowsTheContentTheJudgesRead(t *testing.T) {
	tests := []struct {
		name    string
		content string
		shown   string
	}{
		{name: "longer than the cut", content: "one  two\n\nthree four five", shown: " one two th...\n"},
		{name: "no longer than the cut", content: "one  two\nsix", shown: " one two six\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newGradeFixture(t, 1, 1)
			writeJudgingSpec(t, fx.track, 12)
			for id, a := range fx.articles {
				a.Content = tt.content
				fx.articles[id] = a
			}

			out, err := fx.grade(t, "q\n")

			require.NoError(t, err)
			assert.Contains(t, out, tt.shown)
		})
	}
}

func TestGrade_ShowsTheWholeContentWithoutACut(t *testing.T) {
	fx := newGradeFixture(t, 1, 1)
	writeJudgingSpec(t, fx.track, 0)
	content := strings.Repeat("a", 4*fixtureContentRunes) + "TAIL"
	for id, a := range fx.articles {
		a.Content = content
		fx.articles[id] = a
	}

	out, err := fx.grade(t, "q\n")

	require.NoError(t, err)
	assert.Contains(t, out, " "+content+"\n")
}

// writeLLMJudge grades every pooled pair 2 as an llm judge that read content cut at contentRunes.
func (fx *gradeFixture) writeLLMJudge(t *testing.T, contentRunes int) string {
	t.Helper()
	judge := meta.Judge{Strategy: string(judgment.StrategyLLM), Provider: "claude-cli", ContentRunes: contentRunes}
	jf := &judgment.File{Meta: meta.Meta{Judge: &judge, PoolRunID: fx.pool.Meta.RunID}}
	for _, entry := range fx.pool.Queries {
		graded := judgment.Entry{QueryID: entry.QueryID}
		for _, doc := range entry.Docs {
			graded.Docs = append(graded.Docs, judgment.GradedDoc{DocID: doc.DocID, Grade: judgment.GradeRelevant})
		}
		jf.Queries = append(jf.Queries, graded)
	}
	path := filepath.Join(fx.track, "trec", "annotations.claude-cli.yaml")
	require.NoError(t, judgment.WriteFile(jf, path))
	return path
}

func TestGrade_ComparesWithAnLLMJudgeOnlyAtItsCut(t *testing.T) {
	t.Run("the same cut", func(t *testing.T) {
		fx := newGradeFixture(t, 1, 1)
		against := fx.writeLLMJudge(t, fixtureContentRunes)

		_, err := fx.grade(t, "q\n", "--against", against)

		require.NoError(t, err)
	})

	t.Run("another cut", func(t *testing.T) {
		fx := newGradeFixture(t, 1, 1)
		against := fx.writeLLMJudge(t, 2*fixtureContentRunes)

		_, err := fx.grade(t, "2\n", "--against", against)

		require.Error(t, err)
		assert.Contains(t, err.Error(), strconv.Itoa(2*fixtureContentRunes))
		assert.NoFileExists(t, filepath.Join(fx.track, "trec", "annotations.manual.yaml"))
	})
}

func TestGrade_RefusesToMixHandGradesReadAtAnotherCut(t *testing.T) {
	fx := newGradeFixture(t, 1, 2)
	_, err := fx.grade(t, "2\nq\n")
	require.NoError(t, err)
	manual, err := judgment.ReadFile(filepath.Join(fx.track, "trec", "annotations.manual.yaml"))
	require.NoError(t, err)
	require.Equal(t, fixtureContentRunes, manual.Judge().ContentRunes, "the manual file records the cut its grades were read at")
	writeJudgingSpec(t, fx.track, 2*fixtureContentRunes)

	_, err = fx.grade(t, "1\n")

	require.Error(t, err)
	assert.Contains(t, err.Error(), strconv.Itoa(fixtureContentRunes))
	assert.Contains(t, slices.Collect(maps.Values(fx.handGrades(t))), judgment.GradeRelevant, "the earlier hand grade is kept")
}

// The judge compares instants, so a bound in another zone shows as its UTC date.
func TestGrade_ScreenShowsAFilterBoundInUTC(t *testing.T) {
	fx := newGradeFixture(t, 1, 1)
	fx.pool.Queries[0].Filters = suite.Filters{PublishedAfter: time.Date(2024, 3, 1, 22, 0, 0, 0, time.FixedZone("", -2*60*60))}
	require.NoError(t, pool.WritePoolFile(fx.pool, filepath.Join(fx.track, "trec", "pool.yaml")))
	fx.writeJudge(t, func(int) int { return judgment.GradeRelevant })

	out, err := fx.grade(t, "q\n")

	require.NoError(t, err)
	filters := regexp.MustCompile(`filters:\s+(.*)\n`).FindStringSubmatch(out)
	require.Len(t, filters, 2, "no filters line in %q", out)
	assert.Equal(t, "published_after=2024-03-02", filters[1])
}

// pgx scans published_at in local time; the screen shows the UTC date filters compare.
func TestGrade_ScreenShowsThePublicationDateInUTC(t *testing.T) {
	fx := newGradeFixture(t, 1, 1)
	eastOfUTC := time.FixedZone("UTC+2", 2*60*60)
	for id, a := range fx.articles {
		a.PublishedAt = time.Date(2024, 3, 5, 23, 30, 0, 0, time.UTC).In(eastOfUTC)
		fx.articles[id] = a
	}

	out, err := fx.grade(t, "q\n")

	require.NoError(t, err)
	assert.Regexp(t, `published:\s+2024-03-05\n`, out)
}

func TestGrade_ScreenShowsNoFiltersLineForAnUnfilteredQuery(t *testing.T) {
	fx := newGradeFixture(t, 1, 1)

	out, err := fx.grade(t, "q\n")

	require.NoError(t, err)
	assert.NotContains(t, out, "filters:")
}

// A session must read the same whatever the judge said, closing lines included.
func TestGrade_SessionHidesTheJudgesGradeAndTheRetrievingEngines(t *testing.T) {
	fx := newGradeFixture(t, 2, 3)
	sessionAgainst := func(judgeGrade int) string {
		fx.writeJudge(t, func(int) int { return judgeGrade })
		require.NoError(t, os.RemoveAll(filepath.Join(fx.track, "trec", "annotations.manual.yaml")))
		out, err := fx.grade(t, strings.Repeat("1\n", 6))
		require.NoError(t, err)
		return out
	}

	againstZero := sessionAgainst(judgment.GradeNotRelev)
	againstThree := sessionAgainst(judgment.GradeHighly)

	assert.Equal(t, againstZero, againstThree)
	assert.NotContains(t, againstZero, retrievingEngine)
	assert.NotContains(t, againstZero, "κ")
}

func TestGrade_RefusesAJudgeFileFromAnotherPool(t *testing.T) {
	fx := newGradeFixture(t, 1, 2)
	fx.pool.Meta = meta.New("pool")
	require.NoError(t, pool.WritePoolFile(fx.pool, filepath.Join(fx.track, "trec", "pool.yaml")))

	_, err := fx.grade(t, "q\n")

	require.Error(t, err)
	assert.NoFileExists(t, filepath.Join(fx.track, "trec", "annotations.manual.yaml"))
}

func TestGrade_SameSeedDrawsTheSameSampleAndAnotherSeedADifferentOne(t *testing.T) {
	fx := newGradeFixture(t, 2, 20)
	fx.writeJudge(t, func(n int) int { return n % 4 })

	sample := func(seed string) []pairKey {
		out, err := fx.grade(t, skipAll(), "--sample", "8", "--seed", seed)
		require.NoError(t, err)
		return fx.shown(out)
	}
	first := sample("1")

	require.Len(t, first, 8)
	assert.Equal(t, first, sample("1"))
	assert.NotElementsMatch(t, first, sample("2"))
}

func TestGrade_WalkDoesNotDependOnPoolOrder(t *testing.T) {
	fx := newGradeFixture(t, 3, 12)
	fx.writeJudge(t, func(n int) int { return n % 4 })
	walk := func() []pairKey {
		out, err := fx.grade(t, skipAll(), "--sample", "16")
		require.NoError(t, err)
		return fx.shown(out)
	}
	before := walk()

	slices.Reverse(fx.pool.Queries)
	for i := range fx.pool.Queries {
		slices.Reverse(fx.pool.Queries[i].Docs)
	}
	require.NoError(t, pool.WritePoolFile(fx.pool, filepath.Join(fx.track, "trec", "pool.yaml")))

	assert.Equal(t, before, walk())
}

func TestGrade_SampleTakesAnEqualShareOfEachJudgeGrade(t *testing.T) {
	fx := newGradeFixture(t, 2, 20)
	fx.writeJudge(t, func(n int) int { return max(0, n%8-4) })

	out, err := fx.grade(t, skipAll(), "--sample", "12")
	require.NoError(t, err)

	assert.Equal(t, map[int]int{0: 3, 1: 3, 2: 3, 3: 3}, gradeCounts(fx.shown(out), fx.judgeGrades(t)))
}

func TestGrade_SampleTakesAShortGradeWholeAndFillsFromTheOthers(t *testing.T) {
	fx := newGradeFixture(t, 2, 20)
	fx.writeJudge(t, func(n int) int {
		if n == 0 {
			return judgment.GradeHighly
		}
		return n % 3
	})

	out, err := fx.grade(t, skipAll(), "--sample", "12")
	require.NoError(t, err)

	shown := fx.shown(out)
	counts := gradeCounts(shown, fx.judgeGrades(t))
	assert.Len(t, shown, 12)
	assert.Equal(t, 1, counts[judgment.GradeHighly])
	for _, grade := range []int{0, 1, 2} {
		assert.GreaterOrEqual(t, counts[grade], 3, "judge grade %d", grade)
	}
}

func TestGrade_ResumedSampleSkipsHandGradedPairsAndKeepsTheRest(t *testing.T) {
	fx := newGradeFixture(t, 2, 20)
	fx.writeJudge(t, func(n int) int { return n % 4 })
	out, err := fx.grade(t, "1\nq\n", "--sample", "8")
	require.NoError(t, err)
	handGraded := fx.shown(out)[0]

	rerun, err := fx.grade(t, skipAll(), "--sample", "8")
	require.NoError(t, err)

	rest := fx.shown(rerun)

	assert.Len(t, rest, 7)
	assert.NotContains(t, rest, handGraded)
	assert.Equal(t, judgment.GradeMarginally, fx.handGrades(t)[handGraded])
}

func gradeCounts(pairs []pairKey, grades map[pairKey]int) map[int]int {
	counts := map[int]int{}
	for _, p := range pairs {
		counts[grades[p]]++
	}
	return counts
}

func TestGrade_HasNoReportFlag(t *testing.T) {
	fx := newGradeFixture(t, 1, 2)

	_, err := fx.grade(t, "", "--report")

	assert.ErrorContains(t, err, "unknown flag: --report")
}

func TestGrade_SessionEndsWithProgressOnly(t *testing.T) {
	fx := newGradeFixture(t, 1, 3)

	partial, err := fx.grade(t, "2\n0\nq\n")
	require.NoError(t, err)
	complete, err := fx.grade(t, "1\n")
	require.NoError(t, err)

	assert.Contains(t, partial, "graded 2 of 3")
	assert.NotContains(t, partial, "bench diff judgments")
	assert.Contains(t, complete, "bench diff judgments --judgments manual,bm25")
}

// cancelAtPrompt cancels once the prompt has shown n times, like Ctrl-C mid-session.
type cancelAtPrompt struct {
	mu      sync.Mutex
	out     bytes.Buffer
	n       int
	cancel  context.CancelFunc
	prompts int
}

func (w *cancelAtPrompt) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.prompts += bytes.Count(p, []byte("q quit >"))
	if w.prompts >= w.n {
		w.cancel()
	}
	return w.out.Write(p)
}

func (w *cancelAtPrompt) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.String()
}

func TestGrade_InterruptAtThePromptEndsTheSessionWithGradesSaved(t *testing.T) {
	fx := newGradeFixture(t, 1, 3)
	stdin, typing := io.Pipe()
	t.Cleanup(func() { _ = typing.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &cancelAtPrompt{n: 2, cancel: cancel}
	cmd := newGradeCmdWithReader(func(*cobra.Command, string) (storage.Reader, error) { return fx.articles, nil })
	cmd.SetIn(stdin)
	cmd.SetOut(out)
	cmd.SetArgs([]string{fx.track, "--against", "bm25"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	go func() { _, _ = io.WriteString(typing, "3\n") }()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the session kept waiting for input after the interrupt")
	}
	shown := fx.shown(out.String())
	require.Len(t, shown, 2)
	assert.Equal(t, judgment.GradeHighly, fx.handGrades(t)[shown[0]])
	assert.Equal(t, judgment.GradeUnjudged, fx.handGrades(t)[shown[1]])
}
