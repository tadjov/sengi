package main

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/tadjov/sengi/internal/bench/judgment"
	"github.com/tadjov/sengi/internal/bench/pool"
	"github.com/tadjov/sengi/internal/bench/spec"
	"github.com/tadjov/sengi/internal/bench/suite"
	"github.com/tadjov/sengi/internal/bench/trackctx"
	"github.com/tadjov/sengi/internal/cli"
	"github.com/tadjov/sengi/internal/storage"
	"github.com/tadjov/sengi/internal/types/document"
)

type gradeFlags struct {
	against string
	sample  int
	seed    uint64
	pg      string
}

type gradeCommand struct {
	flags      gradeFlags
	openReader articleReaderOpener
}

func newGradeCmd() *cobra.Command { return newGradeCmdWithReader(openArticleReader) }

func newGradeCmdWithReader(openReader articleReaderOpener) *cobra.Command {
	var f gradeFlags
	cmd := &cobra.Command{
		Use:   "grade [track] --against <strategy|path>",
		Short: "Grade pooled docs by hand",
		Long: `Walks the track's pool one (query, doc) pair at a time and writes each hand
grade to trec/annotations.manual.yaml, the file bench judge --strategy manual
creates. The file is created or merged first, so hand grades survive a re-pool.

Each screen shows the query, its narrative and the article, its content cut
where the LLM and jev judges cut it, at the spec's judging.content_runes, or
whole when the spec sets none. An llm or jev --against judge, and hand grades
already in the file, must have read the same cut. The --against judge's grade
and the engines that retrieved the doc stay hidden. Answer with one line: 0-3
grades, s skips, u undoes the last grade, q quits. Every grade is saved before
the next pair shows, so a rerun resumes where the last session stopped.

--sample N walks N pairs drawn from the pairs the --against judge graded, an
equal share per grade (a grade with fewer pairs gives the rest to the others).
The same pool, judge file and --seed give the same sample and order in every
session. Without --sample every pool pair still ungraded is walked.

A session never shows the judge's grades, so it ends with progress only. Once
the walk is graded, bench diff judgments --judgments manual,<set> measures the
agreement over the pairs graded both by hand and by the judge.`,
		Example: `  bench grade tracks/cc-news/fts --against bm25 --sample 150 --pg "$PG_CONNECTION_STRING"
  bench diff judgments tracks/cc-news/fts --judgments manual,bm25 --reference manual`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return gradeCommand{flags: f, openReader: openReader}.execute(cmd, args)
		},
	}
	cmd.Flags().StringVar(&f.against, "against", "", "Judgment set or annotations path to compare hand grades with")
	cmd.Flags().IntVar(&f.sample, "sample", 0, "Walk a stratified sample of N pairs (0 = every ungraded pair)")
	cmd.Flags().Uint64Var(&f.seed, "seed", 1, "Seed for the sample and the order of docs within a query")
	cmd.Flags().StringVar(&f.pg, "pg", "", "Postgres connection for the articles (or set PG_CONNECTION_STRING)")
	_ = cmd.MarkFlagRequired("against")
	return cmd
}

func (g gradeCommand) execute(cmd *cobra.Command, args []string) error {
	if g.flags.sample < 0 {
		return fmt.Errorf("--sample must be 0 or more, got %d", g.flags.sample)
	}
	tr, err := trackctx.Resolve(trackInputs(args))
	if err != nil {
		return err
	}
	bs, err := spec.LoadFromFile(tr.Spec)
	if err != nil {
		return fmt.Errorf("load spec: %w", err)
	}
	contentRunes := bs.Judging.ContentRunes
	suites, err := specSuites(bs)
	if err != nil {
		return err
	}
	pf, err := pool.ReadPoolFile(tr.Pool)
	if err != nil {
		return fmt.Errorf("read pool: %w", err)
	}
	againstPath := tr.JudgmentsPath(g.flags.against)
	against, err := judgment.ReadFile(againstPath)
	if err != nil {
		return fmt.Errorf("read --against judgments: %w", err)
	}
	if err := pf.CheckJudgedAgainst(against.Meta.PoolRunID); err != nil {
		return fmt.Errorf("--against %s: %w", againstPath, err)
	}
	if err := judgment.CheckContentCut(against.Judge(), contentRunes); err != nil {
		return fmt.Errorf("--against %s was %w", againstPath, err)
	}

	manualPath := tr.JudgmentsPath(judgment.JudgmentSetName(judgment.StrategyManual, ""))
	manual, err := mergeManualJudgments(judgment.ManualFile{Pool: pf, PoolRef: tr.Relative(tr.Pool), Path: manualPath, ContentRunes: contentRunes})
	if err != nil {
		return err
	}
	session := &gradingSession{
		out:          cmd.OutOrStdout(),
		answers:      readLines(cmd.InOrStdin()),
		manual:       manual,
		manualPath:   manualPath,
		hand:         indexGrades(manual),
		narratives:   queryNarratives(suites),
		contentRunes: contentRunes,
	}
	session.walk = gradingWalk(pf, indexGrades(against), g.flags.sample, g.flags.seed)
	if session.remaining() > 0 {
		if session.reader, err = g.openReader(cmd, g.flags.pg); err != nil {
			return err
		}
	}
	if err := session.run(cmd.Context()); err != nil {
		return err
	}
	// A session reports progress only, since agreement would reveal the judge's grades.
	w := cmd.OutOrStdout()
	cli.Done(w, "Hand grades saved: "+manualPath)
	walked := len(session.walk)
	if left := session.remaining(); left > 0 {
		fmt.Fprintf(w, "graded %d of %d; rerun to continue\n", walked-left, walked)
	} else {
		fmt.Fprintf(w, "all %d graded; run bench diff judgments --judgments manual,%s for the agreement\n", walked, g.flags.against)
	}
	return nil
}

func mergeManualJudgments(m judgment.ManualFile) (*judgment.File, error) {
	existing, err := judgment.ReadFileIfExists(m.Path)
	if err != nil {
		return nil, fmt.Errorf("read existing manual judgments: %w", err)
	}
	if existing != nil && existing.Judge().Strategy != string(judgment.StrategyManual) {
		return nil, fmt.Errorf("%s was graded by %q, not by hand: merging would relabel its grades as manual",
			m.Path, existing.Judge())
	}
	return m.Write(existing)
}

func queryNarratives(suites []*suite.TestSuite) map[string]string {
	narratives := map[string]string{}
	for _, s := range suites {
		for _, q := range s.Queries {
			narratives[q.ID] = q.Narrative
		}
	}
	return narratives
}

type pairKey struct {
	queryID string
	docID   uuid.UUID
}

type gradingPair struct {
	query *pool.PoolEntry
	docID uuid.UUID
}

func (p gradingPair) key() pairKey { return pairKey{queryID: p.query.QueryID, docID: p.docID} }

// indexGrades points at each doc's grade inside jf, so setting one edits jf.
func indexGrades(jf *judgment.File) map[pairKey]*judgment.GradedDoc {
	grades := make(map[pairKey]*judgment.GradedDoc)
	for i := range jf.Queries {
		for j := range jf.Queries[i].Docs {
			doc := &jf.Queries[i].Docs[j]
			grades[pairKey{queryID: jf.Queries[i].QueryID, docID: doc.DocID}] = doc
		}
	}
	return grades
}

// gradingWalk groups pairs by query and shuffles docs, independent of pool order and hand grades.
func gradingWalk(pf *pool.PoolFile, judgeGrades map[pairKey]*judgment.GradedDoc, sampleSize int, seed uint64) []gradingPair {
	rng := rand.New(rand.NewPCG(seed, 0))
	var pairs []gradingPair
	for i := range pf.Queries {
		for _, doc := range pf.Queries[i].Docs {
			pairs = append(pairs, gradingPair{query: &pf.Queries[i], docID: doc.DocID})
		}
	}
	slices.SortFunc(pairs, func(a, b gradingPair) int {
		return cmp.Or(cmp.Compare(a.query.QueryID, b.query.QueryID), cmp.Compare(a.docID.String(), b.docID.String()))
	})
	if sampleSize > 0 {
		pairs = stratifiedSample(pairs, judgeGrades, sampleSize, rng)
	}

	byQuery := make(map[string][]gradingPair)
	for _, p := range pairs {
		byQuery[p.query.QueryID] = append(byQuery[p.query.QueryID], p)
	}
	walk := make([]gradingPair, 0, len(pairs))
	for _, queryID := range slices.Sorted(maps.Keys(byQuery)) {
		docs := byQuery[queryID]
		slices.SortFunc(docs, func(a, b gradingPair) int { return cmp.Compare(a.docID.String(), b.docID.String()) })
		rng.Shuffle(len(docs), func(i, j int) { docs[i], docs[j] = docs[j], docs[i] })
		walk = append(walk, docs...)
	}
	return walk
}

// stratifiedSample draws an equal share per judge grade; a grade short of its share passes the rest on.
func stratifiedSample(pairs []gradingPair, judgeGrades map[pairKey]*judgment.GradedDoc, size int, rng *rand.Rand) []gradingPair {
	var strata [judgment.GradeHighly + 1][]gradingPair
	total := 0
	for _, p := range pairs {
		doc, ok := judgeGrades[p.key()]
		if !ok || doc.Grade < judgment.GradeNotRelev || doc.Grade > judgment.GradeHighly {
			continue
		}
		strata[doc.Grade] = append(strata[doc.Grade], p)
		total++
	}
	for _, stratum := range strata {
		rng.Shuffle(len(stratum), func(i, j int) { stratum[i], stratum[j] = stratum[j], stratum[i] })
	}
	bySize := make([]int, len(strata))
	for grade := range bySize {
		bySize[grade] = grade
	}
	slices.SortStableFunc(bySize, func(a, b int) int { return cmp.Compare(len(strata[a]), len(strata[b])) })

	remaining := min(size, total)
	sample := make([]gradingPair, 0, remaining)
	for i, grade := range bySize {
		take := min(len(strata[grade]), remaining/(len(bySize)-i))
		sample = append(sample, strata[grade][:take]...)
		remaining -= take
	}
	return sample
}

type gradingAction int

const (
	actionGrade gradingAction = iota
	actionSkip
	actionUndo
	actionQuit
)

type gradingSession struct {
	out          io.Writer
	answers      <-chan string
	reader       storage.Reader
	walk         []gradingPair
	manual       *judgment.File
	manualPath   string
	hand         map[pairKey]*judgment.GradedDoc
	narratives   map[string]string
	contentRunes int
}

func (s *gradingSession) ungraded(p gradingPair) bool {
	return s.hand[p.key()].Grade == judgment.GradeUnjudged
}

func (s *gradingSession) remaining() int {
	n := 0
	for _, p := range s.walk {
		if s.ungraded(p) {
			n++
		}
	}
	return n
}

func (s *gradingSession) run(ctx context.Context) error {
	var gradedPositions []int
	for position := 0; position < len(s.walk); {
		pair := s.walk[position]
		if !s.ungraded(pair) {
			position++
			continue
		}
		if err := s.show(ctx, position); err != nil {
			return err
		}
		action, grade := s.readAction(ctx, len(gradedPositions) > 0)
		switch action {
		case actionGrade:
			if err := s.setGrade(pair, grade); err != nil {
				return err
			}
			gradedPositions = append(gradedPositions, position)
			position++
		case actionSkip:
			position++
		case actionUndo:
			position = gradedPositions[len(gradedPositions)-1]
			gradedPositions = gradedPositions[:len(gradedPositions)-1]
			if err := s.setGrade(s.walk[position], judgment.GradeUnjudged); err != nil {
				return err
			}
		case actionQuit:
			return nil
		}
	}
	return nil
}

func (s *gradingSession) setGrade(p gradingPair, grade int) error {
	s.hand[p.key()].Grade = grade
	if err := judgment.WriteFile(s.manual, s.manualPath); err != nil {
		return fmt.Errorf("save hand grade: %w", err)
	}
	return nil
}

// readLines streams r's lines; an early exit leaves the goroutine holding only stdin.
func readLines(r io.Reader) <-chan string {
	lines := make(chan string)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	return lines
}

// readAction reads until an answer is valid; end of input or an interrupt quits.
func (s *gradingSession) readAction(ctx context.Context, canUndo bool) (gradingAction, int) {
	for {
		fmt.Fprint(s.out, cli.Strong.Sprint("grade 0-3 · s skip · u undo · q quit > "))
		var line string
		select {
		case <-ctx.Done():
			fmt.Fprintln(s.out)
			return actionQuit, 0
		case answer, ok := <-s.answers:
			if !ok {
				fmt.Fprintln(s.out)
				return actionQuit, 0
			}
			line = answer
		}
		switch answer := strings.TrimSpace(line); answer {
		case "0", "1", "2", "3":
			return actionGrade, int(answer[0] - '0')
		case "s":
			return actionSkip, 0
		case "q":
			return actionQuit, 0
		case "u":
			if canUndo {
				return actionUndo, 0
			}
			cli.Warn(s.out, "nothing to undo in this session")
		default:
			cli.Warn(s.out, fmt.Sprintf("%q is not 0-3, s, u or q", answer))
		}
	}
}

func (s *gradingSession) show(ctx context.Context, position int) error {
	pair := s.walk[position]
	articles, err := s.reader.GetByIDs(ctx, []uuid.UUID{pair.docID})
	if err != nil {
		return fmt.Errorf("read article %s: %w", pair.docID, err)
	}

	w := s.out
	header := fmt.Sprintf("── %d/%d ── %s", position+1, len(s.walk), pair.query.QueryID)
	if pair.query.Category != "" {
		header += " · " + string(pair.query.Category)
	}
	fmt.Fprintf(w, "\n%s\n", cli.Accent.Sprint(header))
	printField(w, "query", pair.query.QueryText)
	printField(w, "narrative", s.narratives[pair.query.QueryID])
	printField(w, "query description", pair.query.QueryDesc)
	printField(w, "filters", formatFilters(pair.query.Filters))
	if len(articles) == 0 {
		cli.Warn(w, fmt.Sprintf("article %s is not in the store", pair.docID))
		return nil
	}
	a := articles[0]
	printField(w, "title", a.Title)
	printField(w, "publisher", publisher(a))
	if !a.PublishedAt.IsZero() {
		printField(w, "published", a.PublishedAt.UTC().Format(time.DateOnly))
	}
	printField(w, "description", a.Description)
	printField(w, "content", contentPreview(a.Content, s.contentRunes))
	return nil
}

func printField(w io.Writer, label, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(w, "%s %s\n", cli.Muted.Sprintf("%-18s", label+":"), value)
}

// publisher shows the domain, which publisher_domain filters compare.
func publisher(a document.Article) string {
	switch {
	case a.Metadata.PublisherName == "":
		return a.PublisherDomain
	case a.PublisherDomain == "":
		return a.Metadata.PublisherName
	default:
		return fmt.Sprintf("%s (%s)", a.Metadata.PublisherName, a.PublisherDomain)
	}
}

func formatFilters(f suite.Filters) string {
	var parts []string
	if f.PublisherDomain != "" {
		parts = append(parts, "publisher_domain="+f.PublisherDomain)
	}
	if !f.PublishedAfter.IsZero() {
		parts = append(parts, "published_after="+formatFilterTime(f.PublishedAfter))
	}
	if !f.PublishedBefore.IsZero() {
		parts = append(parts, "published_before="+formatFilterTime(f.PublishedBefore))
	}
	return strings.Join(parts, " ")
}

func formatFilterTime(t time.Time) string {
	t = t.UTC()
	if t.Equal(t.Truncate(24 * time.Hour)) {
		return t.Format(time.DateOnly)
	}
	return t.Format(time.RFC3339)
}

// contentPreview puts the excerpt the judges read on one line.
func contentPreview(content string, runes int) string {
	return strings.Join(strings.Fields(judgment.ContentExcerpt(content, runes)), " ")
}
