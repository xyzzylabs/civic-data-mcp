package portals

import (
	"context"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestDataStoreCatalogMatchesProbe(t *testing.T) {
	const portal = "barcelona"
	api := ckanSites[portal] + "/api/3/action/"
	resource := `{"id":"` + ckanRID + `","name":"Rows","format":"CSV","datastore_active":true,"state":"active","package_id":"` + ckanPID + `"}`
	catalog := ckanSuccess(`{"count":1,"results":[` + ckanFixture(resource) + `]}`)
	meta := Source{URL: api + "package_search?rows=1000&sort=name%20asc", AccessDate: "2025-01-01", Bytes: len(catalog), SHA256: snapshot.Hash(catalog)}
	c, err := NewDataStoreCatalog(portal, meta, catalog)
	if err != nil || !c.Has(ckanPID, ckanRID) || c.Has(ckanOther, ckanRID) {
		t.Fatal("resource identity mismatch", err)
	}

	body := ckanSuccess(`{"resource_id":"` + ckanRID + `","limit":5,"offset":0,"total":1,"fields":[{"id":"_id","type":"int"},{"id":"x","type":"text"}],"records":[{"_id":1,"x":"0"}]}`)
	src := Source{URL: api + "datastore_search?limit=5&offset=0&resource_id=" + ckanRID + "&sort=_id+asc", AccessDate: "2025-01-02", Bytes: len(body), SHA256: snapshot.Hash(body)}
	ctx, store := t.Context(), t.TempDir()
	seed := c.resources[ckanRID]
	attempt := probe(ctx, store, seed, seed.Options[0], func(_ context.Context, address string) (payload, error) {
		if address != src.URL {
			t.Fatal("unexpected data URL")
		}
		return payload{src, body}, nil
	})
	if attempt.Code != "sampled" {
		t.Fatal("native probe failed")
	}
	// Read-only reconstruction must find exactly what the native probe wrote.
	got, err := c.Page(ctx, store, ckanPID, ckanRID, src, body, false)
	if err != nil || got.CaptureID != attempt.CaptureID || len(got.Sources) != 2 || !seed.MatchesSource(got.Sources[0]) {
		t.Fatal("native replay mismatch", err)
	}
	fresh, err := c.Page(ctx, t.TempDir(), ckanPID, ckanRID, src, body, true)
	if err != nil || fresh.CaptureID != attempt.CaptureID {
		t.Fatal("different capture bytes", err)
	}
	bad := src
	bad.URL += "&other=1"
	if _, err := c.Page(ctx, store, ckanPID, ckanRID, bad, body, true); err == nil {
		t.Fatal("unbound source URL accepted")
	}
	if _, err := c.Page(ctx, store, ckanPID, ckanRID, src, append(body, ' '), true); err == nil {
		t.Fatal("modified bytes accepted")
	}
}
