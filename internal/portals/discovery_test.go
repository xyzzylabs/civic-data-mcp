package portals

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestVerifiedDiscoveryIdentityAndCompleteness(t *testing.T) {
	raw := ckanSuccess(`{"count":1,"results":[` + ckanFixture(ckanDS) + `]}`)
	dir := t.TempDir()
	for _, p := range []string{"cnmc", "renfe", "valencia"} {
		u := DiscoveryURL(p, 0)
		if u == "" || !permitted(p, u) || DiscoveryURL(p, 1) != "" {
			t.Fatal(u)
		}
		src := Source{URL: u, Bytes: len(raw), SHA256: snapshot.Hash(raw), AccessDate: "2026-12-23"}
		d := Discovery{Portal: p, Sources: []Source{src}}
		setManifest := func() {
			b, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(dir, p+"-sources.json"), b, 0600); err != nil {
				t.Fatal(err)
			}
		}
		setManifest()
		if err := os.WriteFile(filepath.Join(dir, d.File(0)), raw, 0600); err != nil {
			t.Fatal(err)
		}
		got, err := LoadDiscovery(dir, p)
		if err != nil || len(got) != 1 || got[0].Portal != p || len(got[0].Options) != 1 || got[0].Options[0].ResourceID != ckanRID {
			t.Fatal(got, err)
		}
		d.Sources = append(d.Sources, src)
		setManifest()
		if _, err := LoadDiscovery(dir, p); err == nil {
			t.Fatal("repeated page")
		}
		src.URL += "&other=true"
		if _, _, err := DiscoveryPage(p, 0, src, raw); err == nil {
			t.Fatal("unbound source")
		}
		src.URL = u
		if _, _, err := DiscoveryPage(p, 0, src, append(raw, ' ')); err == nil {
			t.Fatal("altered bytes")
		}
		if _, err := ckanDiscovery(p, src, ckanSuccess(`{"count":2,"results":[]}`), nil); err == nil {
			t.Fatal("incomplete page")
		}
	}
	if _, err := LoadDiscovery(dir, "../cnmc"); err == nil {
		t.Fatal("untrusted path")
	}
}
