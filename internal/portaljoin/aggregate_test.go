package portaljoin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestAggregateExactAndPaged(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "measures", "code,value,keep,hidden\n01,0.10,y,x\n01,0.20,y,x\n1,-0,y,x\n,5,n,x\n, ,y,x", "code", "value", "keep")
	b := installCSV(t, root, "measures", "value,keep,code\n-0.000000000000000001,y,01\nNaN,y,1\n1e4,y,1\n12.,y,1\n+9007199254740993,y,02", "code", "value", "keep")
	q := AggregateRequest{TableIDs: []string{a.ID, b.ID}, GroupBy: []string{"code"}, Value: "value", Filters: map[string]string{"keep": "y"}, Limit: 2}
	v, err := Aggregate(t.Context(), root, q)
	if err != nil || v.SelectedRows != 9 || v.FilteredRows != 1 || v.TotalGroups != 4 || *v.NextOffset != 2 || v.Groups[0].Key[0] != "" || v.Groups[0].Numeric.Sum != "" || v.Groups[0].Numeric.Missing != 1 || v.Groups[1].Numeric.Sum != "0.299999999999999999" {
		t.Fatal(v, err)
	}
	if *v.Numeric != (DecimalStats{Valid: 5, Invalid: 3, Missing: 1, Zeros: 1, Sum: "9007199254740993.299999999999999999", Min: "-0.000000000000000001", Max: "9007199254740993"}) {
		t.Fatal(v.Numeric)
	}
	q.Offset = *v.NextOffset
	next, err := Aggregate(t.Context(), root, q)
	if err != nil || next.NextOffset != nil || next.Groups[1].Key[0] != "1" || next.Groups[1].Numeric.Sum != "0" || next.GroupsSHA256 != v.GroupsSHA256 || next.ResultSHA256 == v.ResultSHA256 {
		t.Fatal(next, err)
	}
	q.Order = "rows"
	q.Offset = 0
	top, err := Aggregate(t.Context(), root, q)
	if err != nil || top.Groups[0].Rows != 4 || top.GroupsSHA256 != v.GroupsSHA256 {
		t.Fatal(top, err)
	}
	q.Filters["keep"] = "absent"
	none, err := Aggregate(t.Context(), root, q)
	if err != nil || none.SelectedRows != 0 || none.Numeric.Sum != "" || none.TotalGroups != 0 || len(none.Groups) != 0 {
		t.Fatal(none, err)
	}
	all, err := Aggregate(t.Context(), root, AggregateRequest{TableID: a.ID})
	if err != nil || all.Numeric != nil || all.TotalGroups != 1 || all.Groups[0].Rows != 5 || len(all.Groups[0].Key) != 0 {
		t.Fatal(all, err)
	}
}

func TestAggregateErrors(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "measure", "category,hidden\n01,xyz", "category")
	for _, q := range []AggregateRequest{{Value: "hidden"}, {Filters: map[string]string{"hidden": "x"}}, {GroupBy: []string{"category", "category"}}, {GroupBy: []string{"hidden"}}, {Order: "random"}, {Limit: 21}, {Offset: -1}} {
		q.TableID = a.ID
		if _, err := Aggregate(t.Context(), root, q); err == nil {
			t.Fatal(q)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Aggregate(ctx, root, AggregateRequest{TableID: a.ID}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var data strings.Builder
	data.WriteString("code,label\n")
	for i := 0; i <= aggregateGroups; i++ {
		fmt.Fprintf(&data, "%d,A\n", i)
	}
	b := installCSV(t, root, "over", data.String())
	if v, err := Aggregate(t.Context(), root, AggregateRequest{TableID: b.ID, GroupBy: []string{"code"}}); err == nil || v.ResultSHA256 != "" {
		t.Fatal("partial result certified")
	}
}

func TestSharedKey(t *testing.T) {
	root := t.TempDir()
	input := func(name, body string) Input { return Input{TableID: installCSV(t, root, name, body).ID} }
	q := CompatibilityRequest{Mode: "shared_key", Request: Request{Left: input("roads", "idTram,id,code_name\n01,1,a"), Right: input("roads", "idTram,id\n01,2")}}
	v := checkedPair(t, root, q, "matched")
	if !slices.Equal(v.CandidateKeys, []string{"idTram"}) || !v.SameDataset || *v.TotalPairs != 1 {
		t.Fatal(v)
	}
	q.Right = input("routes", "idTram,id\n01,2")
	checkedPair(t, root, q, "needs_review")
	q.Right = input("roads", "idTram,code_name\n01,b")
	checkedPair(t, root, q, "needs_review")
	q.Right = input("roads", "id,other\n01,b")
	checkedPair(t, root, q, "no_common_axis")
}

func TestEqualityMatchesMaterialized(t *testing.T) {
	root := t.TempDir()
	body := "a,b,label\n01,x,left\n01,x,again\n1,x,other\n01,,missing\n01,x,end\n" + strings.Repeat("<", 86) + ",x,too_long\n"
	a := installCSV(t, root, "a", body)
	b := installCSV(t, root, "b", "a,b,label\n1,x,one\n01,x,zero\n01,x,more\n01,x,last\n")
	for _, unique := range []bool{false, true} {
		x, y := a.ID, b.ID
		if unique {
			y = x
		}
		in := func(id string) Input {
			return Input{TableID: id, MatchFields: []string{"a", "b"}, Columns: []string{"label"}}
		}
		for _, off := range []int{0, 1, 2, 4, 8, 90} {
			q := Request{Left: in(x), Right: in(y), Limit: 3, Offset: off, UniquePairs: unique}
			w, err := q.validate()
			if err != nil {
				t.Fatal(err)
			}
			l, err := readTable(t.Context(), root, x)
			if err != nil {
				t.Fatal(err)
			}
			r, err := readTable(t.Context(), root, y)
			if err != nil {
				t.Fatal(err)
			}
			want, err := execute(t.Context(), l, r, q, w, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Join(t.Context(), root, q)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("unique=%v offset=%d got %+v want %+v err %v", unique, off, got, want, err)
			}
			if off == 0 {
				var exported, expected []Match
				sink := func(m Match) error { exported = append(exported, m); return nil }
				v, err := run(t.Context(), root, q, sink)
				if err != nil || v.ResultSHA256 != got.ResultSHA256 {
					t.Fatal(v, err)
				}
				_, err = execute(t.Context(), l, r, q, w, func(m Match) error { expected = append(expected, m); return nil })
				if err != nil || !reflect.DeepEqual(exported, expected) {
					t.Fatal(exported, expected, err)
				}
			}
		}
	}
	q := Request{Left: Input{TableID: a.ID, MatchFields: []string{"a"}}, Right: Input{TableID: b.ID, MatchFields: []string{"a"}}}
	path := filepath.Join(root, tableDir, b.ID, "source")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("a,b\n1,x\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "out.ndjson")
	if _, err := Export(t.Context(), root, dest, q); err == nil {
		t.Fatal("tamper accepted")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestEqualityDeepPage(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("requires 64-bit pagination")
	}
	root := t.TempDir()
	n := 500003
	data := "id,label\n" + strings.Repeat("x,y\n", n)
	side := func(name string) Input {
		return Input{TableID: installCSV(t, root, name, data).ID, MatchFields: []string{"id"}}
	}
	q := Request{Left: side("a"), Right: side("b"), Offset: n*n - 2, Limit: 1}
	out, err := Join(t.Context(), root, q)
	if err != nil || out.TotalPairs != n*n || out.NextOffset == nil || *out.NextOffset != n*n-1 || out.Matches[0].LeftOffset != n-1 || out.Matches[0].RightOffset != n-2 {
		t.Fatal(out, err)
	}
}
