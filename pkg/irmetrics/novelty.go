package irmetrics

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// DuplicateGroups names the group of copies each document belongs to, such as
// one story syndicated on several sites. A document it leaves out is a group
// of its own.
type DuplicateGroups map[uuid.UUID]string

func (g DuplicateGroups) groupOf(doc uuid.UUID) string {
	if group, ok := g[doc]; ok {
		return "group:" + group
	}
	return "doc:" + doc.String()
}

// NoveltyNDCGAtK is LinearNDCGAtK with each group of copies counted once
// (Fröbe et al., ECIR 2020): in the ranking only the first-ranked document of
// a group gains, whatever its grade, and the ideal ranking holds one document
// per group at the group's highest grade.
func (g DuplicateGroups) NoveltyNDCGAtK(ranked []uuid.UUID, judgments map[uuid.UUID]int, k int) float64 {
	if k <= 0 || len(ranked) == 0 || len(judgments) == 0 {
		return 0
	}

	seen := make(map[string]bool)
	var dcg float64
	for i, doc := range ranked[:min(k, len(ranked))] {
		group := g.groupOf(doc)
		if seen[group] {
			continue
		}
		seen[group] = true
		if rel := judgments[doc]; rel >= 1 {
			dcg += linearGain(rel) / math.Log2(float64(i+2))
		}
	}

	highestGrade := make(map[string]int)
	for doc, rel := range judgments {
		if rel >= 1 {
			group := g.groupOf(doc)
			highestGrade[group] = max(highestGrade[group], rel)
		}
	}
	ideal := slices.Sorted(maps.Values(highestGrade))
	slices.Reverse(ideal)
	var idcg float64
	for i, rel := range ideal[:min(k, len(ideal))] {
		idcg += linearGain(rel) / math.Log2(float64(i+2))
	}

	if idcg == 0 {
		return 0
	}
	return dcg / idcg
}

// ParseDuplicateGroups reads one "id<TAB>group" line per document. A
// malformed line, an id that is not a UUID, an empty group or an id listed
// twice is an error.
func ParseDuplicateGroups(r io.Reader) (DuplicateGroups, error) {
	groups := make(DuplicateGroups)
	scanner := bufio.NewScanner(r)
	for line := 1; scanner.Scan(); line++ {
		fields := strings.Split(scanner.Text(), "\t")
		if len(fields) != 2 {
			return nil, fmt.Errorf("duplicate groups line %d: want id<TAB>group, got %d fields", line, len(fields))
		}
		doc, err := uuid.Parse(fields[0])
		if err != nil {
			return nil, fmt.Errorf("duplicate groups line %d: parse id %q: %w", line, fields[0], err)
		}
		if fields[1] == "" {
			return nil, fmt.Errorf("duplicate groups line %d: id %s has an empty group", line, doc)
		}
		if previous, ok := groups[doc]; ok {
			return nil, fmt.Errorf("duplicate groups line %d: id %s is already in group %q", line, doc, previous)
		}
		groups[doc] = fields[1]
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read duplicate groups: %w", err)
	}
	return groups, nil
}
