package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"strings"
	"testing"
)

func TestHistorySamplingPlan(t *testing.T) {
	b := portals.Result{Mode: "socrata", Request: portals.Request{Columns: []string{"lat", "lon", "date"}, Limit: 500}}
	a := queries(b, 3668731)
	if len(a) != 7 || a[1].Order != "early" || a[2].Order != "late" || a[3].Order != "south" || a[4].Order != "north" || a[6].Order != "tail" || a[6].Offset != 0 {
		t.Fatal(a)
	}
	b.Request.DatasetID = "tasf-thgu"
	if !queries(b, 3668731)[1].PublisherPoint {
		t.Fatal("missing GeoJSON supplement")
	}
	b.Request.DatasetID = "small"
	if rows := queries(b, 503); len(rows) != 2 || rows[1].Offset != 500 {
		t.Fatal(rows)
	}
	b.Mode = "diba_cido"
	a = queries(b, 21507)
	if len(a) != 5 || a[len(a)-1].Offset != 21500 {
		t.Fatal(a)
	}
	for _, h := range a {
		if h.Offset%h.Limit != 0 {
			t.Fatal(h)
		}
	}
	b.Mode = "ckan_datastore"
	b.Request.ResourceID = "current"
	b.Datasets = []portals.Dataset{{Resources: []portals.Resource{{ID: "current", Mode: b.Mode, Name: "2026"}, {ID: "1", Mode: b.Mode, Name: "2019"}, {ID: "2", Mode: b.Mode, Name: "2023"}, {ID: "3", Mode: b.Mode, Name: "2018"}, {ID: "4", Mode: "metadata", Name: "1990"}, {ID: "5", Mode: b.Mode, Name: "Other sheet"}}}}
	e := editionQueries(b)
	if len(e) != 3 || e[0].ResourceID != "3" || e[1].ResourceID != "1" || e[2].ResourceID != "2" {
		t.Fatal(e)
	}
}
func TestHistoryJournalCohort(t *testing.T) {
	good := `{"base_sample_id":"a"}`
	for _, s := range []string{"", good, `{"base_sample_id":"c"}`, `{"base_sample_id":"a","base_sample_id":"b"}`, `{"base_sample_id":"a","error":"request failed"}`} {
		if _, err := readJournal(strings.NewReader(s), []string{"a", "b"}); err == nil {
			t.Fatal(s)
		}
	}
	if _, err := readJournal(strings.NewReader(good), []string{"a", "a"}); err == nil {
		t.Fatal("duplicate id")
	}
}
