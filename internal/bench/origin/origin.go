// Package origin names where a suite query came from.
package origin

import (
	"fmt"
	"slices"
)

type Origin string

const (
	// Editorial queries were written for the track.
	Editorial Origin = "editorial"
	// Orcas queries were drawn from ORCAS, Bing's click log.
	Orcas Origin = "orcas"
)

var origins = []Origin{Editorial, Orcas}

func Parse(s string) (Origin, error) {
	if o := Origin(s); slices.Contains(origins, o) {
		return o, nil
	}
	return "", fmt.Errorf("unknown origin %q (known: %v)", s, origins)
}
