package annualtable_test

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/annualtable"
	"github.com/xyzzylabs/civic-data-mcp/internal/payloadcheck"
)

func hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func TestCellEvidence(t *testing.T) {
	const header = "année,g,m,量,note\r\n"
	const empty = "2024,É,rooms,\"\",\"one\r\n\r\n\"\"two\"\"\""
	const ignored = "2023,A,memo,unparsed,"
	const zero = "2024,É,qty,0,end"
	const text = header + empty + "\r\n" + ignored + "\n" + zero
	sel := annualtable.Selection{Year: "année", Group: "g", Metric: "m", Value: "量", Select: []string{"qty", "rooms", "other"}}
	got, err := annualtable.Project(text, sel)
	if err != nil {
		t.Fatal(err)
	}
	if got.SourceSHA256 != hash(text) || len(got.Rows) != 2 || !slices.Equal(got.Ignored, []int{2}) {
		t.Fatalf("unexpected panel %+v", got)
	}
	if first := got.Rows[0]; first.Year != 2023 || first.Group != "A" || !slices.Equal(first.Records, []int{0, 0, 0}) || !slices.Equal(first.Evidence, make([]*annualtable.Locator, 3)) {
		t.Fatalf("ignored pair gained evidence %+v", first)
	}
	row := got.Rows[1]
	if row.Year != 2024 || row.Group != "É" || !slices.Equal(row.Records, []int{3, 1, 0}) || *row.Values[0] != 0 || row.Values[1] != nil || row.Values[2] != nil || row.Evidence[2] != nil {
		t.Fatalf("zero, empty and absent must remain distinct %+v", row)
	}
	for i, raw := range []string{zero, empty} {
		loc := row.Evidence[i]
		if loc == nil || loc.Column != "量" || loc.Record != row.Records[i] || loc.SHA256 != hash(raw) || text[loc.Start:loc.End] != raw {
			t.Fatalf("incorrect locator %d: %+v", i, loc)
		}
	}
	// Changing a quoted line terminator changes raw evidence, even though
	// decoding the cells gives the same values.
	changed, err := annualtable.Project(strings.ReplaceAll(text, "\r\n", "\n"), sel)
	if err != nil || changed.SourceSHA256 == got.SourceSHA256 || !reflect.DeepEqual(changed.Rows[1].Values, row.Values) ||
		changed.Rows[1].Evidence[1].SHA256 == row.Evidence[1].SHA256 || changed.Rows[1].Evidence[0].SHA256 != row.Evidence[0].SHA256 {
		t.Fatalf("record digests do not match the edited byte ranges: %+v %v", changed, err)
	}
	if _, _, err := annualtable.Locations(text, sel.Year, sel.Group); err == nil {
		t.Error("the wide locator must still reject repeated pairs")
	}
}

func TestPublisherDialectPreservesRawBytes(t *testing.T) {
	sel := annualtable.Selection{Year: "y", Group: "g", Metric: "m", Value: "v", Select: []string{"x"}}
	for _, sep := range []string{";", ",", "\t"} {
		header := "\ufeff" + strings.Join([]string{"\"y\"", "g", "m", "v", "memo"}, sep) + "\r\n"
		body := strings.Join([]string{"2024", "\"A, B\"", "x", "0", "\"a\r\nb\""}, sep)
		text := header + body + "\r\n"
		if report := payloadcheck.Check([]byte(text), "csv", true, []string{"y", "g", "m", "v"}); !report.Valid {
			t.Fatalf("valid table rejected: %+v", report)
		}
		got, err := annualtable.ProjectValidated(text, sel)
		if err != nil || got.SourceSHA256 != hash(text) || len(got.Rows) != 1 || got.Rows[0].Group != "A, B" {
			t.Fatalf("unexpected result %+v %v", got, err)
		}
		loc := got.Rows[0].Evidence[0]
		if loc == nil || int(loc.Start) != len(header) || text[loc.Start:loc.End] != body || loc.SHA256 != hash(body) {
			t.Fatalf("wrong source range %+v", loc)
		}
		if _, err := annualtable.Project(text, sel); err == nil {
			t.Error("the strict CLI must not autodetect a BOM or another dialect")
		}
	}
	for _, bad := range []string{"y;g,m;v\n2024;A;x;0\n", strings.Repeat("x", annualtable.MaxBytes+1)} {
		if _, err := annualtable.ProjectValidated(bad, sel); err == nil {
			t.Error("expected invalid publisher table")
		}
	}
}

func TestWideAgreement(t *testing.T) {
	const text = "y,g,v,n\n2024,A,0,\"first\r\nline\"\n2025,A,,\r\n"
	counts, err := annualtable.Counts(text, "y", "g", "v")
	if err != nil || len(counts) != 2 || *counts[0].Count != 0 || counts[1].Count != nil {
		t.Fatalf("counts: %+v %v", counts, err)
	}
	notes, err := annualtable.Notes(text, "y", "g", "n")
	if err != nil || len(notes) != 2 || *notes[0].Note != "first\nline" || notes[1].Note != nil {
		t.Fatalf("notes: %+v %v", notes, err)
	}
	sum, locs, err := annualtable.Locations(text, "y", "g")
	if err != nil || sum != hash(text) || len(locs) != 2 {
		t.Fatalf("locations: %+v %v", locs, err)
	}
	for i, loc := range locs {
		if loc.Digest != hash(text[loc.Start:loc.End]) || loc.Record != i+1 || counts[i].Record != loc.Record || notes[i].Record != loc.Record {
			t.Fatalf("inconsistent record %+v", loc)
		}
	}
}

func TestNoPartialPanel(t *testing.T) {
	const header = "y,g,m,v\n"
	const valid = header + "2024,A,qty,1\n"
	sel := annualtable.Selection{Year: "y", Group: "g", Metric: "m", Value: "v", Select: []string{"qty"}}
	reject := func(text string, q annualtable.Selection) {
		t.Helper()
		got, err := annualtable.Project(text, q)
		if err == nil || !reflect.DeepEqual(got, annualtable.Panel{}) {
			t.Fatalf("expected no results after failure, got %+v %v", got, err)
		}
	}
	for _, s := range []string{
		"", header, valid + "\n", valid + "2024,A,qty,2", valid + "2025,B,qty,01",
		valid + "2025,A,qty,\xff", valid + "2025,A,qty,1\r", valid + "2025,B,memo,x\n2025,B,memo,y",
		valid + "2025, A,qty,0", valid + "2024,x,qty", valid + strings.Repeat("x", annualtable.MaxBytes),
	} {
		reject(s, sel)
	}
	for _, names := range [][]string{nil, {"qty", "qty"}, {" bad"}, {"\xff"}, make([]string, annualtable.MaxMetrics+1)} {
		sel.Select = names
		reject(valid, sel)
	}
	sel.Select = []string{"qty"}
	sel.Metric = sel.Group
	reject(valid, sel)
}

func ExampleProject() {
	const csv = "year,group,metric,value\n2024,A,rooms,\n2024,A,orders,0\n"
	panel, err := annualtable.Project(csv, annualtable.Selection{
		Year: "year", Group: "group", Metric: "metric", Value: "value",
		Select: []string{"orders", "rooms", "staff"},
	})
	if err != nil {
		panic(err)
	}
	row := panel.Rows[0]
	fmt.Println(row.Records)
	for _, loc := range row.Evidence {
		if loc != nil {
			fmt.Println(loc.Column, csv[loc.Start:loc.End])
		}
	}
	// Output:
	// [2 1 0]
	// value 2024,A,orders,0
	// value 2024,A,rooms,
}
