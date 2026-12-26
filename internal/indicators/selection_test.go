package indicators

import (
	"strings"
	"testing"
)

func selectionRequest() SelectionQuery {
	id := func(s string) string { return strings.Repeat(s, 64) }
	return SelectionQuery{CatalogID: id("a"), Directories: []string{id("b")}, Measurement: "consumption",
		Candidates: []SelectionInput{
			{ID: id("1"), ValueSide: ValueSide{IDs: []string{id("2")}}},
			{ID: id("3"), ValueSide: ValueSide{IDs: []string{id("4")}}},
		},
		Keys: []SelectionKey{
			{Fields: []string{"place", "city"}, Scope: true},
			{Fields: []string{"yr", "year"}, Period: "year"},
			{Fields: []string{"mo", "month"}, Period: "month"},
		},
	}
}

func TestSelectionQuery(t *testing.T) {
	q := selectionRequest()
	axis, err := q.validate()
	if err != nil || q.Period != "latest" || q.Minimum != 100 {
		t.Fatalf("defaults: %+v %v", q, err)
	}
	if period, scope, ok := axis.decode(`["0001","2024","2"]`); !ok || scope != `["0001"]` || period != "2024-02" {
		t.Fatalf("period=%s scope=%s ok=%v", period, scope, ok)
	}
	for _, v := range []string{`["001","2024"]`, `["001","0000","12"]`, `["001","2024","13"]`, `["001","2024","0"]`, `["001","2024","Q3"]`, `["001","2024.0","9"]`, "bad JSON"} {
		if _, _, ok := axis.decode(v); ok {
			t.Errorf("accepted %q", v)
		}
	}
	q.Minimum = 75
	q.Keys[0].Scope = false
	q.Keys[0].Municipality = true
	q.Keys[2].MonthEnds = map[string]int{"Q2": 6, "H1": 6}
	q.Period = "2024-06"
	axis, err = q.validate()
	if err != nil || q.Minimum != 75 {
		t.Fatal(err)
	}
	for _, key := range []string{`["001","2024","Q2"]`, `["001","2024","H1"]`} {
		if p, _, ok := axis.decode(key); !ok || p != q.Period {
			t.Fatal(key)
		}
	}
	if _, _, ok := axis.decode(`["001","2024","6"]`); ok {
		t.Error("unmapped label accepted")
	}
	q.Keys = q.Keys[:2]
	q.Period = "2024"
	if _, err = q.validate(); err != nil {
		t.Fatal(err)
	}
}

func TestSelectionRejectsInvalidRequest(t *testing.T) {
	cases := map[string]func(*SelectionQuery){
		"single": func(q *SelectionQuery) {
			q.Candidates = q.Candidates[:1]
			for i := range q.Keys {
				q.Keys[i].Fields = q.Keys[i].Fields[:1]
			}
		},
		"source repeated":  func(q *SelectionQuery) { q.Candidates[1].ID = q.Candidates[0].ID },
		"no directories":   func(q *SelectionQuery) { q.Directories = nil },
		"sample repeated":  func(q *SelectionQuery) { q.Candidates[1].IDs = q.Candidates[0].IDs },
		"invalid sample":   func(q *SelectionQuery) { q.Candidates[0].IDs = []string{"bad"} },
		"no sample":        func(q *SelectionQuery) { q.Candidates[0].IDs = nil },
		"missing field":    func(q *SelectionQuery) { q.Keys[0].Fields = q.Keys[0].Fields[:1] },
		"duplicate year":   func(q *SelectionQuery) { q.Keys[2].Period = "year" },
		"no year":          func(q *SelectionQuery) { q.Keys[1].Period = "" },
		"no scope":         func(q *SelectionQuery) { q.Keys[0].Scope = false },
		"invalid scope":    func(q *SelectionQuery) { q.Keys[1].Scope = true },
		"invalid month":    func(q *SelectionQuery) { q.Period = "2025-13" },
		"bad month format": func(q *SelectionQuery) { q.Period = "2025-1" },
		"wrong grain":      func(q *SelectionQuery) { q.Period = "2025" },
		"invalid label":    func(q *SelectionQuery) { q.Keys[2].MonthEnds = map[string]int{"Q1": 0} },
		"wrong labels":     func(q *SelectionQuery) { q.Keys[1].MonthEnds = map[string]int{"Q1": 3} },
		"minimum too high": func(q *SelectionQuery) { q.Minimum = 101 },
		"minimum negative": func(q *SelectionQuery) { q.Minimum = -1 },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			q := selectionRequest()
			change(&q)
			if _, err := q.validate(); err == nil {
				t.Error("accepted invalid request")
			}
		})
	}
}

func TestSelectionKeepsFlagsByExactKey(t *testing.T) {
	v := newValueIndex("energy")
	measure := Measure{Field: "energy", Unit: "kWh"}
	side := ValueSide{Flags: []string{"quality"}}
	for _, quality := range []string{"", "suppressed"} {
		err := v.add(map[string]any{"place": "X", "year": "2024", "energy": "0", "quality": quality}, measure, side, []ValueKey{{Left: "place"}, {Left: "year"}}, true, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	const key = `["X","2024"]`
	if !v.flaggedKeys[key] || v.cells[key] != "" || v.Flagged != 1 || v.Duplicates != 1 {
		t.Fatalf("lost suppression: %+v", v)
	}
}
