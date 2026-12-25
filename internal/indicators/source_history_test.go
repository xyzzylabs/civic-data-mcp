package indicators

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func historyTable(t *testing.T, root, day, url, raw string) DataVersion {
	t.Helper()
	data := []byte(raw)
	file := filepath.Join(t.TempDir(), "data.csv")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	pin, _ := json.Marshal(tables.TablePin{DatasetID: "totals", Format: "csv", AccessDate: day, URL: url, SHA256: snapshot.Hash(data)})
	info, err := tables.ImportTable(root, file, bytes.NewReader(pin))
	if err != nil {
		t.Fatal(err)
	}
	return DataVersion{Table: info.ID}
}

func TestSourceHistoryValues(t *testing.T) {
	root := t.TempDir()
	tools := registered(t)
	const url = "https://data.example.org/totals.csv"
	a := historyTable(t, root, "2024-06-02", url, "year,kwh,flag\n2019,120,\n2020,0,\n2021,42,withheld\n2022,1,\n")
	b := historyTable(t, root, "2024-06-04", url, "kwh,year,flag\n0,2019,\n0,2020,\n20,2021,\n16,2023,\n")
	c := historyTable(t, root, "2024-06-04", url, "kwh,year,flag\n1,2019,\n0,2020,\n20,2021,\n16,2023,\n")
	fields := &SeriesFields{Field: "kwh", Keys: []string{"year"}, Flags: []string{"flag"}}
	q := HistoryQuery{Versions: []DataVersion{a, b, c}, Values: fields}
	run := func() HistoryReport {
		req, _ := json.Marshal(q)
		return tools.call(t, root, "source_history", string(req)).(HistoryReport)
	}
	h := run()
	if h.Digest == "" || h.Digest != run().Digest || h.Summary["changed_values"] != 2 {
		t.Fatal(h)
	}
	x := h.Rows[0].Versions
	v := x[1].Delta
	if v.Changed != 1 || v.Decreased != 1 || v.Unchanged != 1 || v.Added != 1 || v.Removed != 1 || v.BecameUsable != 1 || v.Partial || len(v.Changes) != 0 || x[0].Coverage.Flagged != 1 || x[2].Order != "supplied_order_same_day" {
		t.Fatal(x, v)
	}
	q.Values.Details = 2
	y := run().Rows[0].Versions
	if y[1].Delta.ChangesSHA != v.ChangesSHA || len(y[1].Delta.Changes) != 2 || len(y[2].Delta.Changes) != 0 || y[2].Delta.Changed != 1 {
		t.Fatal(y)
	}
	other := historyTable(t, root, "2024-06-04", url+"?other", "year,kwh,flag\n2020,1,\n")
	for _, bad := range []HistoryQuery{
		{Versions: []DataVersion{b, a}}, {Versions: []DataVersion{a, a}}, {Versions: []DataVersion{a, other}},
		{Versions: q.Versions, Values: &SeriesFields{Field: "kwh", Keys: []string{"kwh"}}},
		{Versions: q.Versions, Values: &SeriesFields{Field: "kwh", Keys: []string{"missing"}}},
		{Versions: q.Versions, DirectoryIDs: []string{a.Table}}, {Versions: q.Versions, PageRequest: PageRequest{Limit: 1}},
	} {
		if _, err := sourceHistory(t.Context(), root, bad); err == nil {
			t.Fatal(bad)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := sourceHistory(ctx, root, q); err == nil {
		t.Fatal("cancellation")
	}
	path := filepath.Join(root, tables.TableDir, b.Table, "source")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("year,kwh,flag\n2020,4,\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if h, err := sourceHistory(t.Context(), root, q); err == nil || len(h.Rows) > 0 {
		t.Fatal("tampered edition returned partial results")
	}
}

func TestSourceDirectoryTimeline(t *testing.T) {
	root := t.TempDir()
	docs := []string{
		addDirectory(t, root, `{"dataset":[{"identifier":"a","title":"A"},{"identifier":"b","title":"B"}]}`, "2024-02-01"),
		addDirectory(t, root, `{"dataset":[{"identifier":"a","title":"A"},{"identifier":"c","title":"C"}]}`, "2024-02-02"),
		addDirectory(t, root, `{"dataset":[{"identifier":"b","title":"D"},{"identifier":"a","title":"A"}]}`, "2024-02-03"),
	}
	q := HistoryQuery{DirectoryIDs: docs, ChangedOnly: true, PageRequest: PageRequest{Limit: 1}}
	h, err := sourceHistory(t.Context(), root, q)
	if err != nil || h.Summary["datasets"] != 3 || h.Total != 2 || *h.Next != 1 || len(h.Rows) != 1 {
		t.Fatal(h, err)
	}
	v := h.Rows[0].Versions
	if v[1].Status != "not_observed" || v[2].Status != "newly_observed" || v[1].RecordSHA != "" {
		t.Fatal(v)
	}
	q.Dataset = "a"
	if h, err := sourceHistory(t.Context(), root, q); err != nil || h.Total != 0 || h.Summary["unchanged"] != 2 {
		t.Fatal(h, err)
	}
	q.DirectoryIDs = []string{docs[1], docs[0]}
	if _, err := sourceHistory(t.Context(), root, q); err == nil {
		t.Fatal("reverse dates")
	}
	for _, raw := range []string{`{}`, `{"versions":[{}]}`, `{"directory_ids":["not an id"]}`, `{"versions":[{"capture_id":"` + strings.Repeat("a", 64) + `","table_id":"` + strings.Repeat("b", 64) + `"}]}`} {
		if _, err := registered(t)["source_history"].Run(root, []byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestPriorValuesAreThreeWay(t *testing.T) {
	index := func(values string) *valueIndex {
		x := newValueIndex("v")
		for i, k := range values {
			v := string(k)
			if k == '-' {
				v = ""
			}
			x.cells[string(rune('a'+i))] = v
		}
		return x
	}
	for _, tc := range []struct{ copy, status string }{
		{"123--", "matches_previous_on_changes"}, {"321--", "matches_current_on_changes"},
		{"626--", "matches_neither_on_changes"}, {"121--", "mixed_on_changes"}, {"-2---", "no_comparable_changes"},
	} {
		e := comparePrior(index("12340"), index("321-"), index(tc.copy))
		if e.Status != tc.status || e.Coverage.Only != 1 || e.Changed != e.Old+e.Current+e.Neither {
			t.Fatal(e)
		}
	}
	// A copy sampled on a different day cannot distinguish those editions.
	a, b := index("12"), index("12")
	a.Pages = []portals.Source{{AccessDate: "2025-01-02"}}
	b.Pages = []portals.Source{{AccessDate: "2025-01-01"}}
	budget := int64(100)
	if _, err := priorValues(t.Context(), t.TempDir(), a, b, ValueSide{}, Measure{}, nil, false, nil, []string{"x"}, &budget); err == nil {
		t.Fatal("unmatched dates")
	}
}
