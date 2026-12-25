package portals

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestVerifiedCatalogueExtract(t *testing.T) {
	id := "abcd-1234"
	q := Request{Portal: "generalitat", DatasetID: id, Limit: 5}
	meta := []byte(`{"assetType":"dataset","id":"abcd-1234","name":"Rows","columns":[{"fieldName":"year","dataTypeName":"Number"}]}`)
	src := Source{URL: sodaBase + "/api/catalog/v1?domains=" + socrataHost + "&only=datasets&limit=500&offset=0&order=dataset_id", AccessDate: "2026-12-23", SHA256: snapshot.Hash([]byte("bulk")), Bytes: 4}
	seed := Seed{Portal: q.Portal, DatasetID: id, Metadata: meta, MetadataSource: src}
	store := t.TempDir()
	for _, tc := range []struct{ b, code string }{{`[{"year":"2025"}]`, "sampled"}, {`[]`, "empty"}, {`null`, "schema_changed"}} {
		a := probe(t.Context(), store, seed, q, func(_ context.Context, u string) (payload, error) {
			b := []byte(tc.b)
			return payload{Source{URL: u, AccessDate: src.AccessDate, SHA256: snapshot.Hash(b), Bytes: len(b)}, b}, nil
		})
		if a.Code != tc.code || len(a.URLs) != 1 || len(a.Sources) != 2 || !seed.MatchesSource(a.Sources[0]) {
			t.Fatal(a)
		}
		if a.Code == "schema_changed" {
			if !seed.MatchesFailure(t.Context(), a) {
				t.Fatal(a)
			}
			a.URLs[0] += "x"
			if seed.MatchesFailure(t.Context(), a) {
				t.Fatal("accepted changed route")
			}
			continue
		}
		page, err := Replay(t.Context(), store, Lookup{ID: a.CaptureID})
		if err != nil || page.Sources[0].URL != src.URL || page.Sources[0].Extract.SHA256 != snapshot.Hash(meta) {
			t.Fatal(page, err)
		}
		changed := seed
		changed.Metadata = []byte("{}")
		if changed.MatchesSource(a.Sources[0]) {
			t.Fatal("changed seed accepted")
		}
	}
}

func TestStaticFileLocations(t *testing.T) {
	id := "5f8974a7-7937-4b50-acbc-89204d570df9"
	raw := ckanSites["barcelona"] + "/dataset/" + id + "/resource/" + id + "/download"
	base := "https://opendata-ajuntament.barcelona.cat/resources/bcn/"
	r := ckanResource{ID: id, Name: "test.csv"}
	ctx := context.WithValue(t.Context(), fileRouteKey{}, r)
	if !validFileLocation(ctx, raw, base+r.Name) {
		t.Fatal("rejected publisher alias")
	}
	for _, bad := range []string{"http://opendata-ajuntament.barcelona.cat/resources/bcn/test.csv", base + "other.csv", base + "../test.csv", base + "x%2ftest.csv", base + "x%252ftest.csv", base + "test.csv?token=x", base + "test.csv#tag", strings.Replace(base, "https://", "https://user@", 1) + r.Name, "https://example.org/test.csv"} {
		if validFileLocation(ctx, raw, bad) {
			t.Fatal("accepted", bad)
		}
	}
	r.TokenRequired = json.RawMessage(`"Yes"`)
	if validFileLocation(context.WithValue(ctx, fileRouteKey{}, r), raw, base+r.Name) {
		t.Fatal("followed a restricted resource")
	}
	aoc := "https://dadesobertes.seu-e.cat/csv/name.csv"
	alias := "https://dadesobertes-etl.seu-e.cat/csv/name.csv"
	if !validFileLocation(ctx, aoc, alias) || validFileLocation(ctx, aoc, alias+"x") || validFileLocation(t.Context(), aoc, alias) || validFileLocation(ctx, aoc, alias+"?x=5") {
		t.Fatal("invalid AOC policy")
	}
}

func TestBarcelonaNamedRecords(t *testing.T) {
	id := "ee7ea708-d341-4f1c-bb2e-14199c197435"
	rid := "5c0dd0e5-158c-45e2-bc78-22c32c9ed6b0"
	r := ckanResource{ID: rid, Format: "JSON", URL: ckanSites["barcelona"] + "/dataset/" + id + "/resource/" + rid + "/download"}
	q := Request{Portal: "barcelona", DatasetID: id, ResourceID: rid, Limit: 1}
	raw := []byte(`{"result":{"fecha":"2025-01-01","ListaDUMS":{"ZonaDUM":[{"plazas":5},{"plazas":6}]}}}`)
	out, err := ckanFileRows(raw, id, r, q)
	if err != nil || len(out.Rows) != 1 || !out.More || *out.Total != 2 || out.Rows[0]["fecha"] != nil {
		t.Fatal(out, err)
	}
	for _, bad := range []string{`{"result":{"ListaDUMS":{"ZonaDUM":[null]}}}`, `{"result":[],"result":[]}`, `{"locations":[]}`, `{"result":{"ListaDUMS":{"ZonaDUM":null}}}`} {
		if _, err := ckanFileRows([]byte(bad), id, r, q); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if _, err := ckanFileRows(raw, "other", r, q); err == nil {
		t.Fatal("unreviewed dataset")
	}
}
