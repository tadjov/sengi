package engine_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/bench/engine"
	"github.com/tadjov/sengi/internal/testcontainer"
)

func TestPgExecutor_CountMatchesCountsEveryRowTheStatementReturns(t *testing.T) {
	ctx := context.Background()
	pool := newBoundQueryPool(ctx, t)
	for _, title := range []string{"Climate change summit", "Climate talks stall", "Change of climate policy", "Stock markets rally"} {
		insertArticle(ctx, t, pool, title)
	}
	exec := engine.NewPgExecutor("pg", pool)
	statement := "SELECT id FROM articles WHERE search_vector @@ plainto_tsquery('english', $1) ORDER BY id LIMIT $2::int"

	unbounded, err := exec.CountMatches(ctx, engine.Request{Query: statement, Args: []any{"climate", nil}})
	require.NoError(t, err)
	bounded, err := exec.CountMatches(ctx, engine.Request{Query: statement, Args: []any{"climate", "1"}})
	require.NoError(t, err)

	assert.Equal(t, int64(3), unbounded)
	assert.Equal(t, int64(1), bounded)
}

func TestEsExecutor_CountMatches(t *testing.T) {
	ctx := context.Background()
	container := testcontainer.NewESContainer(ctx, t)
	esRequest(t, http.MethodPut, container.Address+"/"+templateIndex, []byte(`{
		"mappings": {"properties": {
			"id": {"type": "keyword"},
			"title": {"type": "text"},
			"embedding": {"type": "dense_vector", "dims": 3, "index": true, "similarity": "cosine"}
		}}
	}`))
	for _, title := range []string{"Climate change summit", "Climate talks stall", "Change of climate policy", "Stock markets rally"} {
		indexDocument(t, container.Address, map[string]any{"id": uuid.NewString(), "title": title, "embedding": []float32{1, 0, 0}})
	}
	exec := engine.NewEsExecutor("elasticsearch", container.Address, templateIndex)

	t.Run("counts a stored template's matches past its size and without total hits", func(t *testing.T) {
		require.NoError(t, exec.RegisterSearchTemplate(ctx, engine.SearchTemplate{
			ID:     "count-match",
			Source: `{"query": {"match": {"title": "{{terms}}"}}, "size": 1, "track_total_hits": false}`,
		}))

		got, err := exec.CountMatches(ctx, engine.Request{SearchTemplateID: "count-match", Params: map[string]any{"terms": "climate"}})

		require.NoError(t, err)
		assert.Equal(t, int64(3), got)
	})

	t.Run("counts an inline body's query", func(t *testing.T) {
		got, err := exec.CountMatches(ctx, engine.Request{Query: `{"query": {"match": {"title": {"query": "climate change", "operator": "and"}}}, "size": 1}`})

		require.NoError(t, err)
		assert.Equal(t, int64(2), got)
	})

	t.Run("refuses a body with a knn search, which has no match set to count", func(t *testing.T) {
		_, err := exec.CountMatches(ctx, engine.Request{Query: `{"query": {"match": {"title": "climate"}}, "knn": {"field": "embedding", "query_vector": [1, 0, 0], "k": 2, "num_candidates": 4}}`})

		assert.ErrorIs(t, err, engine.ErrNotCountable)
	})
}
