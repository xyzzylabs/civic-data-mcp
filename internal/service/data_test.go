package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func prepareRoad(t *testing.T, root string) string {
	t.Helper()
	const name = "2024_04_Abril_TRAMS_TRAMS.csv"
	const body = "idTram,data,estatActual,estatPrevist\n001,20240401000000,0,1\n002,20240401000500,6,0\n001,20240402000000,1,1\n"
	a, _ := tabular.Adapter(name)
	pin := snapshot.Pin{File: name, Synthetic: true, SHA256: snapshot.Hash([]byte(body))}
	pins, err := json.Marshal(map[string]any{"access_date": "2026-12-18", "inputs": []snapshot.Pin{pin}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	manifest, file := filepath.Join(dir, "inputs.json"), filepath.Join(dir, name)
	if err = os.WriteFile(manifest, pins, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := snapshot.Import(root, manifest, file, "2024-04", a)
	if err != nil {
		t.Fatal(err)
	}
	return s.ID
}

func TestSourcePageIntegrity(t *testing.T) {
	root := t.TempDir()
	id := prepareRoad(t, root)
	day := "20240401"
	q := DataRequest{SnapshotID: id, Filter: "data", Equals: &day, Prefix: true, Columns: []string{"estatActual", "idTram"}, Limit: 1}
	page, err := QueryData(root, q)
	if err != nil || page.Total != 3 || page.Matched != 2 || page.Next == "" || !reflect.DeepEqual(page.Rows, [][]string{{"0", "001"}}) {
		t.Fatal(page, err)
	}
	q.Cursor = page.Next
	second, err := QueryData(root, q)
	if err != nil || second.Next != "" || !reflect.DeepEqual(second.Rows, [][]string{{"6", "002"}}) {
		t.Fatal(second, err)
	}
	receipt, err := GetEvidence(root, Lookup{second.EvidenceID})
	if err != nil || !reflect.DeepEqual(receipt.Data, &second) {
		t.Fatal(receipt, err)
	}
	q.Limit = 2
	_, err = QueryData(root, q)
	code(t, err, "invalid_request")
	q = DataRequest{SnapshotID: id, Group: "idTram", Limit: 1}
	page, err = QueryData(root, q)
	if err != nil || page.Distinct != 2 || len(page.Groups) != 1 || page.Groups[0] != (GroupCount{Value: "001", Count: 2}) || page.Next == "" {
		t.Fatal(page, err)
	}
	q.Cursor = page.Next
	last, err := QueryData(root, q)
	if err != nil || last.Next != "" || !reflect.DeepEqual(last.Groups, []GroupCount{{Value: "002", Count: 1}}) {
		t.Fatal(last, err)
	}
	desc, err := DescribeDataset(root, DatasetRequest{id})
	if err != nil || desc.Table == nil || desc.Table.Rows != 3 {
		t.Fatal(desc, err)
	}
	for _, value := range []string{last.EvidenceID, desc.EvidenceID} {
		wrong := value[:len(value)-64] + strings.Repeat("0", 64)
		_, err = GetEvidence(root, Lookup{wrong})
		code(t, err, "evidence_unavailable")
	}
	path := filepath.Join(root, id, "source.csv")
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("altered\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{last.EvidenceID, desc.EvidenceID} {
		_, err = GetEvidence(root, Lookup{value})
		code(t, err, "digest_mismatch")
	}
}

func TestSourceRequestLimits(t *testing.T) {
	root := t.TempDir()
	id := prepareRoad(t, root)
	blank := ""
	for _, q := range []DataRequest{
		{Limit: -1}, {Limit: 21}, {Columns: []string{"idTram", "idTram"}}, {Columns: []string{"other"}}, {Filter: "idTram"}, {Equals: &blank}, {Filter: "other", Equals: &blank}, {Prefix: true, Filter: "data", Equals: &blank}, {Group: "other"}, {Group: "idTram", Columns: []string{"data"}}, {Cursor: "1.invalid"},
	} {
		q.SnapshotID = id
		_, err := QueryData(root, q)
		code(t, err, "invalid_request")
	}
	// A filter that fits only without a cursor must fail up front.
	long := ""
	q := DataRequest{SnapshotID: id, Filter: "data", Equals: &long, Limit: 1}
	raw, _ := json.Marshal(q)
	long = strings.Repeat("1", 1316-len(raw))
	if _, err := QueryData(root, q); err != nil {
		t.Fatal(err)
	}
	long += "1"
	_, err := QueryData(root, q)
	code(t, err, "budget_exceeded")
	noise := prepare(t, root, fixture.Rows)
	_, err = QueryData(root, DataRequest{SnapshotID: noise.SnapshotID})
	code(t, err, "unsupported_edition")
}
