package spec

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/bench/origin"
)

const originSpec = validSpecHeader + `engines:
  pg:
    type: postgres
    connection: "postgresql://localhost/test"
jobs:
  - name: every-query
    suite: suite.yaml
    engines: [pg]
  - name: real-queries
    suite: suite.yaml
    origin: %s
    engines: [pg]
`

func TestParse_JobOrigin(t *testing.T) {
	s, err := Parse(fmt.Appendf(nil, originSpec, "orcas"))
	require.NoError(t, err)

	assert.Empty(t, s.Jobs[0].Origin, "a job without origin takes every query")
	assert.Equal(t, origin.Orcas, s.Jobs[1].Origin)
}

func TestParse_RejectsAnUnknownJobOriginNamingTheJob(t *testing.T) {
	_, err := Parse(fmt.Appendf(nil, originSpec, "bing"))

	require.Error(t, err)
	assert.ErrorContains(t, err, "real-queries")
	assert.ErrorContains(t, err, "bing")
}
