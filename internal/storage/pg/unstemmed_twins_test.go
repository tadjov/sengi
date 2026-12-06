package pg_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/storage"
	"github.com/tadjov/sengi/internal/testcontainer"
	"github.com/tadjov/sengi/internal/types/document"
	"github.com/tadjov/sengi/internal/types/language"
)

// stemmedOnlyIndex is the bm25 index the fuzzy pilot ran on, before the unstemmed twins.
const stemmedOnlyIndex = `
	CREATE TABLE articles_stemmed_only AS
		SELECT id, title, description, content, published_at, publisher_domain FROM articles;
	CREATE INDEX idx_articles_stemmed_only ON articles_stemmed_only USING bm25 (
		id,
		(title::pdb.simple('stemmer=english', 'stopwords_language=english')),
		(description::pdb.simple('stemmer=english', 'stopwords_language=english')),
		(content::pdb.simple('stemmer=english', 'stopwords_language=english')),
		published_at,
		(publisher_domain::pdb.literal)
	) WITH (key_field = 'id', target_segment_count = 1, mutable_segment_rows = 1000)`

type scoredArticle struct {
	ID    uuid.UUID
	Score float32
}

func TestParadeDBUnstemmedTwins_LeaveStemmedScoresAsTheyWere(t *testing.T) {
	ctx := context.Background()
	server := testcontainer.NewPGContainerWithConfig(ctx, t, testcontainer.PGConfig{Engine: storage.ParadeDB, Unmigrated: true})
	db := newDatabase(t, server.ConnString)
	_, err := load(t, db, storage.ParadeDB, corpusOf(weaponsArticles(), nil), storage.LoadOptions{BatchSize: 100, Concurrency: 1})
	require.NoError(t, err)
	conn, err := pgx.Connect(ctx, db)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close(ctx) })
	_, err = conn.Exec(ctx, stemmedOnlyIndex)
	require.NoError(t, err)

	queries := map[string]string{
		"exact, every word in any field": `
			SELECT id, pdb.score(id) FROM %s
			WHERE (title &&& 'chemical'::text::pdb.boost(3) OR description &&& 'chemical'::text::pdb.boost(2) OR content &&& 'chemical'::text)
			  AND (title &&& 'weapons'::text::pdb.boost(3) OR description &&& 'weapons'::text::pdb.boost(2) OR content &&& 'weapons'::text)
			ORDER BY pdb.score(id) DESC, id`,
		"fuzzy on the stemmed fields": `
			SELECT id, pdb.score(id) FROM %s
			WHERE (title &&& 'chemicl'::text::pdb.fuzzy(2, f, t)::pdb.boost(3) OR description &&& 'chemicl'::text::pdb.fuzzy(2, f, t)::pdb.boost(2) OR content &&& 'chemicl'::text::pdb.fuzzy(2, f, t))
			  AND (title &&& 'wepons'::text::pdb.fuzzy(1, f, t)::pdb.boost(3) OR description &&& 'wepons'::text::pdb.fuzzy(1, f, t)::pdb.boost(2) OR content &&& 'wepons'::text::pdb.fuzzy(1, f, t))
			ORDER BY pdb.score(id) DESC, id`,
	}
	for name, statement := range queries {
		t.Run(name, func(t *testing.T) {
			withTwins := scored(t, conn, statement, "articles")
			pilot := scored(t, conn, statement, "articles_stemmed_only")

			assert.NotEmpty(t, pilot)
			assert.Equal(t, pilot, withTwins)
		})
	}
}

func scored(t *testing.T, conn *pgx.Conn, statement, table string) []scoredArticle {
	t.Helper()
	rows, err := conn.Query(context.Background(), fmt.Sprintf(statement, table))
	require.NoError(t, err)
	articles, err := pgx.CollectRows(rows, pgx.RowToStructByPos[scoredArticle])
	require.NoError(t, err)
	return articles
}

func weaponsArticles() []document.Article {
	texts := []struct{ title, description, content string }{
		{"Chemical weapons used in Syria", "Inspectors confirm the attack", "The watchdog found chemical weapons were used."},
		{"Chemicals plant reopens", "A weapon of the trade", "The chemical maker resumed work after the weapons inspection."},
		{"Weapons talks stall", "No deal on chemicals", "Negotiators left without an agreement."},
		{"Storm hits the coast", "Thousands without power", "The storm made landfall overnight."},
	}
	articles := make([]document.Article, len(texts))
	for i, text := range texts {
		id := uuid.NewSHA1(fixtureNamespace, fmt.Appendf(nil, "weapons-%d", i))
		articles[i] = document.Article{
			ID:              id,
			URL:             "https://news.example.com/" + id.String(),
			Title:           text.title,
			Description:     text.description,
			Content:         text.content,
			Language:        language.English,
			PublisherDomain: "example.com",
		}
	}
	return articles
}
