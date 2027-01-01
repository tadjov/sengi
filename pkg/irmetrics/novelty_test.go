package irmetrics

import (
	"math"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDuplicateGroups_NoveltyNDCGAtK(t *testing.T) {
	ids := newIDs(5)
	story, storyCopy, other, marginal, missed := ids[0], ids[1], ids[2], ids[3], ids[4]
	groups := DuplicateGroups{story: "wire", storyCopy: "wire"}
	discount := func(rank int) float64 { return math.Log2(float64(rank + 1)) }

	tests := []struct {
		name      string
		ranked    []uuid.UUID
		judgments map[uuid.UUID]int
		k         int
		want      float64
	}{
		{
			name:      "the second copy gains nothing and the ideal counts the group once",
			ranked:    []uuid.UUID{story, other, storyCopy, marginal},
			judgments: map[uuid.UUID]int{story: 3, storyCopy: 3, other: 2, marginal: 1},
			k:         10,
			want: (3/discount(1) + 2/discount(2) + 1/discount(4)) /
				(3/discount(1) + 2/discount(2) + 1/discount(3)),
		},
		{
			name:      "the first-ranked copy takes the group, and the ideal its highest grade",
			ranked:    []uuid.UUID{storyCopy, story, other},
			judgments: map[uuid.UUID]int{story: 3, storyCopy: 1, other: 2},
			k:         10,
			want:      (1/discount(1) + 2/discount(3)) / (3/discount(1) + 2/discount(2)),
		},
		{
			name:      "an id the groups leave out is its own group",
			ranked:    []uuid.UUID{other, marginal},
			judgments: map[uuid.UUID]int{other: 2, marginal: 1, missed: 3},
			k:         10,
			want:      (2/discount(1) + 1/discount(2)) / (3/discount(1) + 2/discount(2) + 1/discount(3)),
		},
		{
			name:      "the cutoff holds for the ranking and the ideal alike",
			ranked:    []uuid.UUID{story, storyCopy, other},
			judgments: map[uuid.UUID]int{story: 3, storyCopy: 3, other: 2},
			k:         2,
			want:      (3 / discount(1)) / (3/discount(1) + 2/discount(2)),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.InDelta(t, tc.want, groups.NoveltyNDCGAtK(tc.ranked, tc.judgments, tc.k), 1e-12)
		})
	}
}

func TestDuplicateGroups_WithoutCopiesNoveltyIsTheStandardNDCG(t *testing.T) {
	ids := newIDs(4)
	judgments := map[uuid.UUID]int{ids[0]: 1, ids[1]: 3, ids[2]: 2}
	ranked := []uuid.UUID{ids[3], ids[0], ids[2], ids[1]}

	assert.InDelta(t, LinearNDCGAtK(ranked, judgments, 3), DuplicateGroups{}.NoveltyNDCGAtK(ranked, judgments, 3), 1e-12)
}

func TestParseDuplicateGroups(t *testing.T) {
	first, second, third := uuid.New(), uuid.New(), uuid.New()

	groups, err := ParseDuplicateGroups(strings.NewReader(
		first.String() + "\tg1\n" + second.String() + "\tg1\n" + third.String() + "\tg2\n"))

	require.NoError(t, err)
	assert.Equal(t, DuplicateGroups{first: "g1", second: "g1", third: "g2"}, groups)
}

func TestParseDuplicateGroups_RejectsMalformedFiles(t *testing.T) {
	id := uuid.New().String()
	tests := map[string]string{
		"a line without a tab":      id + " g1\n",
		"an id that is not a uuid":  "not-a-uuid\tg1\n",
		"an empty group":            id + "\t\n",
		"one id in two lines":       id + "\tg1\n" + id + "\tg2\n",
		"a line with a third field": id + "\tg1\textra\n",
	}
	for name, file := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := ParseDuplicateGroups(strings.NewReader(file))
			assert.Error(t, err)
		})
	}
}
