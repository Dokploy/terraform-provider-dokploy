package resources

import (
	"fmt"
	"strings"
)

type createdCandidate struct {
	ID        string
	CreatedAt string
}

// pickCreated returns the candidate missing from the pre-create snapshot,
// the newest one if there are several.
func pickCreated(what string, candidates []createdCandidate, existing map[string]bool) (string, error) {
	var fresh []createdCandidate
	for _, c := range candidates {
		if !existing[c.ID] {
			fresh = append(fresh, c)
		}
	}
	if len(fresh) == 0 {
		return "", fmt.Errorf("Dokploy accepted the %s but it was not found afterwards; check Dokploy and import it if it exists", what)
	}
	best := fresh[0]
	for _, c := range fresh[1:] {
		if c.CreatedAt == "" || best.CreatedAt == "" {
			ids := make([]string, len(fresh))
			for i, f := range fresh {
				ids[i] = f.ID
			}
			return "", fmt.Errorf("Dokploy accepted the %s but several identical ones were created at the same time (%s); import the right one", what, strings.Join(ids, ", "))
		}
		if c.CreatedAt > best.CreatedAt {
			best = c
		}
	}
	return best.ID, nil
}
