package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/testcontainer"
)

// The count is the engine's whole match set, so a template's LIMIT must not
// cap it, and a vector engine, which ranks the corpus rather than matching
// part of it, is left out.
func TestValidate_MatchCountsCountEachEnginesWholeMatchSet(t *testing.T) {
	ctx := context.Background()
	container := testcontainer.NewPGContainerWithCleanup(ctx, t)
	conn, err := pgx.Connect(ctx, container.ConnString)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(ctx) })
	for _, title := range []string{"Climate change summit", "Climate talks stall", "Change of climate policy", "Stock markets rally"} {
		_, err := conn.Exec(ctx,
			"INSERT INTO articles (id, title, content, url, language) VALUES (gen_random_uuid(), $1, $1, 'http://example.test/' || md5($1), 'eng')", title)
		require.NoError(t, err)
	}
	es := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/_count"):
			_, _ = w.Write([]byte(`{"count": 2}`))
		case strings.HasSuffix(r.URL.Path, "/_validate/query"):
			_, _ = w.Write([]byte(`{"valid": true}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(es.Close)
	track := matchCountTrack(t, container.ConnString, es.URL)

	out, err := execute(t, newValidateCmd(), track, "--match-counts")

	require.NoError(t, err, out)
	counts := out[strings.Index(out, "Match counts"):]
	assert.Regexp(t, `q-climate\s+match=all\s+3\s+2\s+no`, counts)
	assert.Regexp(t, `Not counted:.*pg-vector`, counts)
}

func matchCountTrack(t *testing.T, pgConn, esURL string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "counts")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "trec"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "spec.yaml"), fmt.Appendf(nil, `schema_version: 1
id: match_counts
engines:
  pg:
    type: postgres
    connection: %[1]q
  pg-vector:
    type: postgres
    connection: %[1]q
  es:
    type: elasticsearch
    connection: %[2]q
    index: articles
jobs:
  - name: keyword
    suite: suite.yaml
    engines: [pg, pg-vector, es]
`, pgConn, esURL), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "suite.yaml"), []byte(`schema_version: 1
id: match_counts
templates:
  - id: pg_all_words
    args: [terms, limit]
    query: |
      SELECT id FROM articles
      WHERE search_vector @@ plainto_tsquery('english', $1)
      ORDER BY id
      LIMIT $2::int
queries:
  - id: q-climate
    text: climate
    behaviour: {match: all, fields: {title: 1}}
    engines:
      pg: { template: pg_all_words, params: { terms: climate, limit: 1 } }
      pg-vector:
        query: "SELECT article_id AS id FROM article_embeddings ORDER BY embedding <=> $1::vector LIMIT 1"
        args: [query_vector]
      es: '{"query": {"match": {"title": "climate"}}, "size": 1}'
`), 0o644))
	return dir
}
