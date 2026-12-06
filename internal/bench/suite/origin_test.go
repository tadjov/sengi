package suite

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/bench/origin"
)

func TestParse_QueryOrigin(t *testing.T) {
	loaded, err := Parse([]byte(validHeader + `queries:
  - id: written
    engines: { pg: "SELECT 1" }
  - id: stated
    origin: editorial
    engines: { pg: "SELECT 1" }
  - id: clicked
    origin: orcas
    engines: { pg: "SELECT 1" }
`))
	require.NoError(t, err)

	origins := map[string]origin.Origin{}
	for _, q := range loaded.Suite.Queries {
		origins[q.ID] = q.Origin
	}
	assert.Equal(t, map[string]origin.Origin{
		"written": origin.Editorial,
		"stated":  origin.Editorial,
		"clicked": origin.Orcas,
	}, origins)
}

func TestParse_RejectsAnUnknownOriginNamingTheQuery(t *testing.T) {
	_, err := Parse([]byte(validHeader + `queries:
  - id: clicked
    origin: bing
    engines: { pg: "SELECT 1" }
`))

	require.Error(t, err)
	assert.ErrorContains(t, err, "clicked")
	assert.ErrorContains(t, err, "bing")
}

func TestQueriesOf(t *testing.T) {
	loaded, err := Parse([]byte(validHeader + `queries:
  - id: written-1
    engines: { pg: "SELECT 1" }
  - id: clicked-1
    origin: orcas
    engines: { pg: "SELECT 1" }
  - id: written-2
    engines: { pg: "SELECT 1" }
`))
	require.NoError(t, err)

	tests := []struct {
		name   string
		origin origin.Origin
		want   []string
	}{
		{name: "no origin takes every query", origin: "", want: []string{"written-1", "clicked-1", "written-2"}},
		{name: "editorial", origin: origin.Editorial, want: []string{"written-1", "written-2"}},
		{name: "orcas", origin: origin.Orcas, want: []string{"clicked-1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, q := range loaded.QueriesOf(tt.origin) {
				got = append(got, q.ID)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
