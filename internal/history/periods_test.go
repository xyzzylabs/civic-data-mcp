package history

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
)

func TestReviewedIntervals(t *testing.T) {
	var rows []rename
	if err := json.Unmarshal(streetNames, &rows); err != nil {
		t.Fatal(err)
	}
	for i := range rows {
		v := rows[i]
		if v.From == "" && v.Until == "" {
			if v.period().status("1900-01-01") != "unknown" {
				t.Fatal(v)
			}
			continue
		}
		if !strings.HasPrefix(v.Period.URL, "https://") || v.Period.Basis == "" || v.Period.AccessDate == "" {
			t.Fatal("missing source", v)
		}
		lo, err := boundary(v.From, false)
		hi, err2 := boundary(v.Until, true)
		if err != nil || err2 != nil || lo != "" && hi != "" && lo >= hi {
			t.Fatal("invalid bounds", v)
		}
		if lo != "" {
			d, _ := time.Parse(time.DateOnly, lo)
			if v.period().status(d.AddDate(0, 0, -1).Format(time.DateOnly)) != "outside" {
				t.Fatal(v)
			}
		}
		if hi != "" && v.period().status(hi) != "outside" {
			t.Fatal(v)
		}
	}
}
func TestNameLookup(t *testing.T) {
	for day, want := range map[string]string{"1863-12-18": "outside", "1863-12-19": "inside", "1992-12-23": "inside", "1992-12-24": "outside"} {
		a, err := lookupNames(t.Context(), "", NameRequest{Street: "Carrer del Doctor Trueta", AsOf: day, Status: want})
		if err != nil || a.Total < 1 {
			t.Fatal(day, a, err)
		}
		for _, e := range a.Rows {
			if e.Code != "367504" || e.Status != want {
				t.Fatal(e)
			}
		}
	}
	p := Period{From: "1939", Until: "1981"}
	for date, want := range map[string]string{"1938-12-31": "outside", "1939-01-01": "unknown", "1940-01-01": "inside", "1981-01-01": "unknown", "1982-01-01": "outside"} {
		if p.status(date) != want {
			t.Fatal(date)
		}
	}
	p = Period{Until: "1979-12-20"}
	if p.status("1979-12-19") != "unknown" || p.status("1979-12-20") != "outside" {
		t.Fatal(p)
	}
	for _, q := range []NameRequest{{Status: "inside"}, {Status: "all", AsOf: "1999-01-01"}, {Street: "-"}, {AsOf: "1900-02-29"}, {Limit: 21}, {Offset: -1}} {
		if _, err := lookupNames(t.Context(), "", q); err == nil {
			t.Fatal(q)
		}
	}
	a, err := lookupNames(t.Context(), "", NameRequest{Street: "La Rambla", Limit: 1})
	if err != nil || a.Total < 3 || a.Next == nil || *a.Next != 1 || a.Rows[0].Code != "034308" {
		t.Fatal(a, err)
	}
	f := testFinder(t)
	h, _, err := f.describe(archives.Item{Titles: []string{"Via Durruti"}})
	if err != nil || h.Entities[0].Period == nil || h.Entities[0].Period.status("1937-01-01") != "inside" {
		t.Fatal(h, err)
	}
	h, _, err = f.describe(archives.Item{Titles: []string{"Via Laietana"}})
	if err != nil || h.Entities[0].Period != nil {
		t.Fatal("transferred a former interval to today's name")
	}
}
