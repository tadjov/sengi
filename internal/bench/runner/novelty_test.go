package runner

import (
	"context"
	"math"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/bench/engine"
	"github.com/tadjov/sengi/internal/bench/spec"
	"github.com/tadjov/sengi/pkg/irmetrics"
)

func TestRunAll_ScoresNoveltyNDCGOnlyWithDuplicateGroups(t *testing.T) {
	story, storyCopy, missed := uuid.UUID{0x1}, uuid.UUID{0x2}, uuid.UUID{0x3}
	grades := map[string]int{story.String(): 3, storyCopy.String(): 3, missed.String(): 2}
	run := func(groups irmetrics.DuplicateGroups) irmetrics.ScoreSet {
		bs := oneJobTrack(t, `queries:
  - id: q1
    engines:
      pg: "SELECT id FROM articles"
`, map[string]spec.Engine{"pg": postgres}, nil)
		cfg := DefaultConfig()
		cfg.WarmupRuns = 0
		cfg.Runs = 1
		cfg.KValues = []int{10}
		cfg.Judgments = map[string]map[string]int{"q1": grades}
		cfg.DuplicateGroups = groups

		result, err := New(cfg).RunAll(context.Background(), bs, map[string]engine.Executor{
			"pg": &rankingExecutor{ranking: []uuid.UUID{story, storyCopy}},
		})

		require.NoError(t, err)
		return result.Jobs[0].Results["q1"]["pg"].Scores
	}

	withGroups := run(irmetrics.DuplicateGroups{story: "wire", storyCopy: "wire"})
	withoutGroups := run(nil)

	// The copy at rank 2 gains nothing, and the ideal holds the story once beside the missed doc.
	assert.InDelta(t, 3/(3+2/math.Log2(3)), withGroups.NoveltyNDCG[10], 1e-12)
	assert.Nil(t, withoutGroups.NoveltyNDCG)
}
