package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	fusion "github.com/xyzzylabs/civic-data-mcp/internal/layers"
)

func TestJoinReceiptAndScope(t *testing.T) {
	root := t.TempDir()
	id := prepareRoad(t, root)
	q := fusion.Request{IDs: []string{id}, Grain: "hour", Start: "2024-04-01T00:00:00+02:00", End: "2024-04-02T00:00:00+02:00", Clock: "Europe/Madrid"}
	result, err := JoinSources(root, q)
	if err != nil || result.Joint != 1 || result.Layers[0].Summary.Records != 2 || result.Next == "" {
		t.Fatal(err)
	}
	r, err := GetEvidence(root, Lookup{result.EvidenceID})
	if err != nil || !reflect.DeepEqual(r.Join, &result) {
		t.Fatal(err)
	}
	checkSpatialReceipt(t, root, r)
	q.Cursor = result.Next
	q.Where = []fusion.Filter{{Column: "idTram", Equals: "001"}}
	_, err = JoinSources(root, q)
	code(t, err, "invalid_request")
	q.Cursor = ""
	page, err := JoinSources(root, q)
	if err != nil || page.Layers[0].Summary.Records != 1 || page.Layers[0].Filtered != 1 {
		t.Fatal(err, page)
	}
	for _, s := range []string{"jn1.invalid", result.EvidenceID[:len(result.EvidenceID)-64] + strings.Repeat("0", 64)} {
		_, err = GetEvidence(root, Lookup{s})
		code(t, err, "evidence_unavailable")
	}
	i := slices.IndexFunc(Tools, func(t Tool) bool { return t.Name == "join_sources" })
	raw, _ := json.Marshal(q)
	if _, err = Tools[i].Run(root, raw); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"radius_m", "lat", "lon"} {
		extra := strings.TrimSuffix(string(raw), "}") + `,"` + field + `":0}`
		_, err = Tools[i].Run(root, []byte(extra))
		code(t, err, "invalid_request")
	}
	q.Clock = ""
	_, err = JoinSources(root, q)
	code(t, err, "invalid_request")
	path := filepath.Join(root, id, "source.csv")
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = GetEvidence(root, Lookup{result.EvidenceID})
	code(t, err, "digest_mismatch")
}

func TestJoinLegacyDescription(t *testing.T) {
	root := t.TempDir()
	id := prepareRoad(t, root)
	d, err := DescribeDataset(root, DatasetRequest{id})
	if err != nil || !slices.Contains(d.Tools, "join_sources") {
		t.Fatal(err, d)
	}
	d.Tools = []string{"query_data"}
	d.EvidenceID = ""
	raw, _ := json.Marshal(d)
	d.EvidenceID = "ds1." + id + "." + snapshot.Hash(raw)
	receipt, err := GetEvidence(root, Lookup{d.EvidenceID})
	if err != nil || !reflect.DeepEqual(receipt.Description, &d) {
		t.Fatal(err, receipt)
	}
}
