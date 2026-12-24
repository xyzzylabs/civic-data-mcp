package portaljoin

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"testing"
)

func TestHistoryTimeAndOverlap(t *testing.T) {
	p := Scope{Portal: "aoc", DatasetID: "02e60e3b-5a66-4b64-a20d-8f402991085a", SampleID: "original", Query: portals.Request{ResourceID: "r"}}
	d := table{scope: p, fields: []Field{{Name: "date"}}, rows: []Row{{"date": "2016-01-12"}}}
	loc, _ := zone("")
	if a := temporalAxis(d, loc); a.Selected == nil || a.Selected.Kind != "day" {
		t.Fatal(a)
	}
	d.scope.History = &HistoryScope{Resources: 1}
	d.scope.SampleID = "historical"
	if a := temporalAxis(d, loc); a.Selected == nil || a.Selected.Kind != "year" {
		t.Fatal(a)
	}
	if !overlappingHistory(p, d.scope) || !overlappingHistory(d.scope, p) {
		t.Fatal("did not detect reused rows")
	}
	p.Query.ResourceID = "other"
	if overlappingHistory(p, d.scope) {
		t.Fatal("unrelated resource")
	}
	if !isYearRange("2011-2021") || isYearRange("2011-2011") || isYearRange("2011-12-01") {
		t.Fatal("interval classification")
	}
}
