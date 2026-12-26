package portals

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func odsCapture(t *testing.T, root, portal string) Attempt {
	t.Helper()
	entry := strings.Replace(odsTestEntry, `{"name":"geo"`, `{"name":"rate","type":"double"},{"name":"attachment","type":"file"},{"name":"geo"`, 1)
	src := odsTestInput(ODSCatalogURL(portal, 0), `{"total_count":1,"results":[`+entry+`]}`)
	seeds, _, err := DiscoveryPage(portal, 0, src.Source, src.Data)
	if err != nil {
		t.Fatal(err)
	}
	s := seeds[0]
	a := probe(t.Context(), root, s, s.Options[0], func(_ context.Context, raw string) (payload, error) {
		return odsTestInput(raw, `{"total_count":1,"results":[{"stop_name":"Centre","count":1,"rate":0.5,"attachment":null,"geo":null}]}`), nil
	})
	if a.Code != "sampled" {
		t.Fatal(a)
	}
	return a
}

func TestODSExpansionSingleCompletePage(t *testing.T) {
	for _, portal := range []string{"fgc", "occitanie", "sncf"} {
		t.Run(portal, func(t *testing.T) {
			root := t.TempDir()
			a := odsCapture(t, root, portal)
			page := ExpansionPage{Limit: 100, Columns: []string{"stop_name", "count", "rate"}, Filters: map[string]string{"stop_name": "L'Hospitalet&limit=2"}}
			dry, err := new(Engine).ExpandOne(t.Context(), root, a.CaptureID, page, false)
			if err != nil || !dry.DryRun || dry.SampleID != "" || !reflect.DeepEqual(dry.MetadataSource, a.Sources[0]) {
				t.Fatal(err, dry)
			}
			u, err := url.Parse(dry.URL)
			if err != nil || u.Host != odsHosts[portal] || u.Path != odsPath+"/stops/records" || u.Query().Get("limit") != "100" || u.Query().Get("offset") != "0" || u.Query().Get("where") != `stop_name="L'Hospitalet&limit=2"` || u.Query().Get("select") != "stop_name,`count`,rate" {
				t.Fatal(err, dry.URL)
			}
			const response = `{"total_count":2,"results":[{"stop_name":"L'Hospitalet&limit=2","count":1,"rate":0.5},{"stop_name":"L'Hospitalet&limit=2","count":2,"rate":null}]}`
			calls := 0
			got, err := expandOne(t.Context(), root, a.CaptureID, page, func(_ context.Context, raw string) (payload, error) {
				if raw != dry.URL {
					t.Fatalf("request changed after projection")
				}
				calls++
				return odsTestInput(raw, response), nil
			})
			if err != nil || calls != 1 || got.More || got.SampleID == "" || got.Receipt == nil || got.Rows != 2 {
				t.Fatal(err, calls, got)
			}
			p, err := ReadSample(t.Context(), root, got.SampleID)
			if err != nil || p.Total == nil || *p.Total != 2 || len(p.Rows) != 2 || !reflect.DeepEqual(p.Request, dry.Request) || p.Mode != "ods_records" || !reflect.DeepEqual(p.Sources[1], *got.Receipt) {
				t.Fatal(err, p)
			}
			seed, err := ExpansionSeed(t.Context(), root, a.CaptureID)
			if err != nil {
				t.Fatal(err)
			}
			forged := *got.Receipt
			forged.URL += "&offset=2"
			if _, err := ReplayExpanded(t.Context(), seed, got.Request, forged, []byte(response)); err == nil {
				t.Fatal("unbound query URL")
			}
		})
	}
}

func TestODSExpansionGuards(t *testing.T) {
	root := t.TempDir()
	a := odsCapture(t, root, "fgc")
	reject := func(context.Context, string) (payload, error) {
		t.Fatal("unexpected data request")
		return payload{}, nil
	}
	for _, page := range []ExpansionPage{
		{Limit: 101, Columns: []string{"count"}}, {Offset: 1, Limit: 1, Columns: []string{"count"}},
		{Limit: 1, Columns: []string{"attachment"}}, {Limit: 1, Columns: []string{"geo"}},
		{Limit: 1, Columns: []string{"rate"}, Filters: map[string]string{"rate": "0.5"}},
		{Limit: 1, Columns: []string{"count"}, Filters: map[string]string{"stop_name": "Centre"}},
		{Limit: 1, Columns: []string{"count"}, Filters: map[string]string{"count": "1 OR 1=1"}},
	} {
		if _, err := expandOne(t.Context(), root, a.CaptureID, page, reject); err == nil {
			t.Fatal(page)
		}
	}
	for _, raw := range []string{
		`{"total_count":2,"results":[{"count":1}]}`,
		`{"total_count":1,"results":[{"count":"1"}]}`,
		`{"total_count":1,"results":[{"count":1,"other":"x"}]}`,
		`{"total_count":1,"results":[{"count":2}]}`,
	} {
		page := ExpansionPage{Limit: 1, Columns: []string{"count"}, Filters: map[string]string{"count": "1"}}
		if strings.Contains(raw, `"count":"1"`) {
			page.Filters = nil
		}
		if _, err := expandOne(t.Context(), root, a.CaptureID, page, func(_ context.Context, u string) (payload, error) { return odsTestInput(u, raw), nil }); err == nil {
			t.Fatal(raw)
		}
	}
	live := Request{Portal: "fgc", DatasetID: "vehicle-positions-gtfs_realtime", Limit: 1, Columns: []string{"count"}}
	if checkODSExpansion(Seed{Metadata: []byte(strings.Replace(odsTestEntry, "stops", live.DatasetID, 1))}, live) == nil {
		t.Fatal("accepted realtime descriptor")
	}
}

// Exercise only offline replay and projection planning against publisher
// captures. An unprojected probe is never passed off as a new data receipt.
func TestODSExpansionPublisherCaptures(t *testing.T) {
	root := os.Getenv("CIVIC_DIRECTORY_STORE")
	if root == "" {
		t.Skip("set CIVIC_DIRECTORY_STORE to verify saved Explore captures")
	}
	targets := map[string]string{
		"fgc/gtfs_agency":                      "agency_timezone",
		"occitanie/autocars-interurbains-2025": "annee",
		"sncf/source-ca-2015":                  "groupe",
	}
	files, err := filepath.Glob(filepath.Join(root, "portal-catalogs", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, file := range files {
		var catalog struct {
			Entries []struct {
				Portal  string
				ID      string `json:"dataset_id"`
				Capture string `json:"capture_id"`
			}
		}
		data, err := os.ReadFile(file)
		if err != nil || json.Unmarshal(data, &catalog) != nil {
			t.Fatal("unable to read publisher catalog", err)
		}
		for _, e := range catalog.Entries {
			col, ok := targets[e.Portal+"/"+e.ID]
			if !ok || e.Capture == "" {
				continue
			}
			preview, err := new(Engine).ExpandOne(t.Context(), root, e.Capture, ExpansionPage{Limit: 100, Columns: []string{col}}, false)
			if err != nil {
				t.Fatal(e.Portal, e.ID, err)
			}
			u, err := url.Parse(preview.URL)
			if err != nil || !preview.DryRun || preview.Receipt != nil || preview.MetadataSource.Extract == nil || u.Host != odsHosts[e.Portal] || u.Path != odsPath+"/"+e.ID+"/records" || u.Query().Get("select") != col || u.Query().Get("offset") != "0" {
				t.Fatal(e.Portal, e.ID, preview, err)
			}
			seen++
		}
	}
	if seen == 0 {
		t.Skip("the local catalog does not have the reference Explore captures")
	}
	t.Logf("verified %d publisher captures offline", seen)
}
