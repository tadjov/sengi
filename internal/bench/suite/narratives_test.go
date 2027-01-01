package suite

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// The cc-news generators write each query's narrative from scripts/narratives,
// so a file must hold one for every query of its suite and nothing else.
func TestNarratives_CoverExactlyTheQueriesOfTheCommittedSuites(t *testing.T) {
	repo := filepath.Join("..", "..", "..")
	suiteOf := map[string]string{
		"cc_news_fts.yaml":    "fts",
		"cc_news_fuzzy.yaml":  "fuzzy",
		"cc_news_hybrid.yaml": "semantic-hybrid",
	}
	for file, track := range suiteOf {
		t.Run(track, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(repo, "scripts", "narratives", file))
			require.NoError(t, err)
			var narratives map[string]string
			require.NoError(t, yaml.Unmarshal(raw, &narratives))
			ls, err := LoadFromFile(filepath.Join(repo, "tracks", "cc-news", track, "suite.yaml"))
			require.NoError(t, err)
			var queryIDs []string
			for _, q := range ls.Suite.Queries {
				queryIDs = append(queryIDs, q.ID)
			}

			assert.ElementsMatch(t, queryIDs, slices.Collect(maps.Keys(narratives)))
			for id, narrative := range narratives {
				assert.NotEmpty(t, strings.TrimSpace(narrative), "query %s", id)
			}
		})
	}
}
