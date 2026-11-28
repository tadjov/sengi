package judgment

import (
	"fmt"
	"strings"

	"github.com/tadjov/sengi/internal/bench/suite"
)

const unnarratedNamed = 5

// ReadsNarrative reports whether the judge grades against each query's narrative.
func (k StrategyKind) ReadsNarrative() bool {
	return k == StrategyLLM || k == StrategyJev
}

// Narratives maps each query of the suites to its narrative, and refuses a
// suite in which any query has none, naming the first few.
func Narratives(suites []*suite.TestSuite) (map[string]string, error) {
	narratives := map[string]string{}
	for _, s := range suites {
		var unnarrated []string
		for _, q := range s.Queries {
			if strings.TrimSpace(q.Narrative) == "" {
				unnarrated = append(unnarrated, q.ID)
				continue
			}
			narratives[q.ID] = q.Narrative
		}
		if len(unnarrated) > 0 {
			return nil, fmt.Errorf("suite %s has no narrative for %s: llm and jev grade each doc against its query's narrative, so write one for every query",
				s.ID, firstFew(unnarrated))
		}
	}
	return narratives, nil
}

func firstFew(ids []string) string {
	if len(ids) <= unnarratedNamed {
		return strings.Join(ids, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(ids[:unnarratedNamed], ", "), len(ids)-unnarratedNamed)
}
