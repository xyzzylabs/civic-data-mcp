package packs

import (
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/layers"
)

func TestMunicipalJoinBindings(t *testing.T) {
	lib, err := Library("")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range lib[1:] {
		for _, s := range p.Sources {
			var start time.Time
			if s.Month != "" {
				start, _, err = snapshot.Month(s.Month, p.Timezone)
				if err != nil {
					t.Fatal(err)
				}
			}
			m, err := s.Adapter().Describe(s.Input, start)
			if err != nil {
				t.Fatal(err)
			}
			m.DeclaredMonth = s.Month
			kind, _ := layers.Capability(m)
			if kind == "" || kind != strings.TrimPrefix(s.DatasetID, "pack:"+p.City+":") {
				t.Fatalf("missing municipal mapping for %s", s.Key)
			}
			copy := *m.Profile
			copy.City = "another-city"
			changed := m
			changed.Profile = &copy
			if layers.Supported(changed) {
				t.Fatal("accepted an unrelated profile")
			}
			changed = m
			changed.Input.SHA256 = strings.Repeat("0", 64)
			if layers.Supported(changed) != (s.Profile.Power != nil) {
				t.Fatal("unexpected join capability on a revision")
			}
		}
	}
}
