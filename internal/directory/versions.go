package directory

import (
	"cmp"
	"reflect"
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

// Versions selects only snapshots made by the same reader and mapping.
// Sort by snapshot ID so identical pins always give a deterministic choice.
func Versions(local []snapshot.Snapshot, s regions.Source) []snapshot.Snapshot {
	a := s.Adapter()
	var start time.Time
	if !a.WholeFile {
		start, _, _ = snapshot.Month(s.Month, a.Zone)
	}
	wanted, err := a.Describe(s.Input, start)
	if err != nil {
		return nil
	}
	transform := wanted.Transform
	if transform == "" {
		transform = snapshot.Transform
	}
	var found []snapshot.Snapshot
	for _, v := range local {
		m := v.Source
		if !m.Input.Synthetic && m.Input.File == s.Input.File && m.Input.URL == s.Input.URL && m.Input.Catalogue == s.Input.Catalogue && m.DatasetID == s.DatasetID && m.DeclaredMonth == s.Month && (m.Parser == wanted.Parser || bicing.AcceptsParser(m)) && m.Transform == transform && m.Publisher == wanted.Publisher && reflect.DeepEqual(m.Profile, s.Profile) {
			found = append(found, v)
		}
	}
	slices.SortFunc(found, func(x, y snapshot.Snapshot) int { return cmp.Compare(x.ID, y.ID) })
	return found
}
