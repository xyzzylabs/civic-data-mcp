package main

import (
	"reflect"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestRetryPlan(t *testing.T) {
	seed := portals.Seed{Options: []portals.Request{{ResourceID: "a", Limit: 5}, {ResourceID: "b", Limit: 5}}}
	a := portals.Attempt{Request: seed.Options[0], Code: "budget_exceeded"}
	b := portals.Attempt{Request: portals.Request{ResourceID: "b", Limit: 1, Columns: []string{"date"}}, Code: "fetch_timeout"}
	if got, ok := selectProbe(seed, []portals.Attempt{a}, "smaller", ""); !ok || got.Options[0].Limit != 1 {
		t.Fatal(got)
	}
	if got, ok := selectProbe(seed, []portals.Attempt{a}, "alternate", ""); !ok || got.Options[0].ResourceID != "b" {
		t.Fatal(got)
	}
	if got, ok := selectProbe(seed, []portals.Attempt{a, b}, "", ""); !ok || !reflect.DeepEqual(got.Options[0], b.Request) {
		t.Fatal(got)
	}
	if _, ok := selectProbe(seed, []portals.Attempt{a, b}, "alternate", ""); ok {
		t.Fatal("duplicate option")
	}
	a.Code = "sampled"
	if _, ok := selectProbe(seed, []portals.Attempt{a, b}, "recheck", ""); ok {
		t.Fatal("sample overwritten")
	}
}
