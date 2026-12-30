package fieldprofile

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProfile(t *testing.T) {
	rows := []map[string]any{
		{"_id": 1, "_full_text": "hidden", "z": 0, "a": false, "é": " \t", "v": nil},
		{"_id": 2, "a": json.Number("0"), "z": "0", "marker": " N/A ", "v": "sample-value"},
		{"_id": 3, "_full_text": "omit", "v": "  "},
	}
	p := Profile(rows)
	if p.Rows != 3 || p.EmptyRows != 1 || p.FieldCount != 5 || p.NonemptyFields != 4 || p.NonemptyCells != 6 || p.EmptyCells != 3 || p.MissingCells != 6 || p.MarkerFields != 1 || p.PossibleMarkers != 1 {
		t.Fatalf("unexpected counts %+v", p.Counts)
	}
	if p.Fields[0].Name != "a" || p.Fields[0].Types["boolean"] != 1 || p.Fields[0].Types["number"] != 1 || p.Fields[0].Missing != 1 || p.Fields[2].Empty != 2 || p.Fields[4].Name != "é" {
		t.Fatal("unexpected per-field counts")
	}
	p.SetDeclaredTypes(map[string]string{"_id": "int", "a": "numeric", "z": "numeric"})
	if p.DeclaredTypes["numeric"] != 2 || len(p.DeclaredTypes) != 1 || p.Fields[0].DeclaredType != "numeric" || p.Types["string"] != 3 {
		t.Fatal("mixed declared and observed types")
	}
	b, err := json.Marshal(p)
	if err != nil || strings.Contains(string(b), "sample-value") || strings.Contains(string(b), "_id") || strings.Contains(string(b), "_full_text") {
		t.Fatal("profile leaked values or technical keys")
	}
	var total Counts
	total.Add(p.Counts)
	total.Add(p.Counts)
	if total.FieldCount != 10 || total.NonemptyCells != 12 || total.Types["number"] != 4 || total.DeclaredTypes["numeric"] != 4 || p.DeclaredTypes["numeric"] != 2 {
		t.Fatal("counts not additive")
	}
}

func TestProfileMarkerAndEmpty(t *testing.T) {
	p := Profile([]map[string]any{{"x": "..", "y": ":", "z": "-", "unknown": "other", "obj": map[string]any{}, "array": []any{}}})
	if p.PossibleMarkers != 3 || p.NonemptyCells != 6 || p.EmptyCells != 0 || p.Types["object"] != 1 || p.Types["array"] != 1 {
		t.Fatal("unexpected inference")
	}
	if p = Profile([]map[string]any{{"_id": 1}}); p.FieldCount != 0 || p.EmptyRows != 1 || p.Fields == nil {
		t.Fatal("technical keys counted as content")
	}
	if p = Profile(nil); p.Rows != 0 || p.Fields == nil || p.Types == nil {
		t.Fatal("empty page")
	}
}
