package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Construct tiny content-addressed snapshots without an archive utility.
// These test the service boundary independently of profile parsing.
func prepared(t *testing.T, root, kind, month string) string {
	t.Helper()
	l := bicing.Locations{Ticks: []int64{1767308400, 1767308700}, Stations: map[string][]bicing.Run{
		"1": {{First: 0, Last: 0, Lat: 41.35, Lon: 2.1}, {First: 1, Last: 1, Lat: 41.36, Lon: 2.1}},
	}}
	index, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte("test")
	m := snapshot.Manifest{Transform: kind, DeclaredMonth: month, Timezone: "Europe/Madrid", Input: snapshot.Pin{Synthetic: true, SHA256: snapshot.Hash(raw)}, IndexSHA256: snapshot.Hash(index), Bytes: int64(len(raw))}
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	id := snapshot.Hash(manifest)
	dir := filepath.Join(root, id)
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for f, b := range map[string][]byte{"archive.7z": raw, "index.json": index, "manifest.json": manifest} {
		if err = os.WriteFile(filepath.Join(dir, f), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestIndependentLocationReceipt(t *testing.T) {
	root := t.TempDir()
	id := prepared(t, root, bicing.LocationVersion, "2026-01")
	q := HistoryRequest{SnapshotID: id, StationID: "1", Limit: 1}
	h, err := GetHistory(root, q)
	if err != nil || len(h.Runs) != 1 || h.MatchedIDs != nil || h.State != nil || h.Next == "" {
		t.Fatal(h, err)
	}
	q.Cursor = h.Next
	page, err := GetHistory(root, q)
	if err != nil || len(page.Runs) != 1 || page.Next != "" || page.EvidenceID == h.EvidenceID {
		t.Fatal(page, err)
	}
	receipt, err := GetEvidence(root, Lookup{page.EvidenceID})
	if err != nil || receipt.History == nil || receipt.Result != nil || receipt.StatusSource != nil {
		t.Fatal(receipt, err)
	}
	prefix, _, _ := strings.Cut(page.EvidenceID, ".")
	_, err = GetEvidence(root, Lookup{prefix + ".unknown"})
	code(t, err, "evidence_unavailable")
	q.StationID = "2"
	_, err = GetHistory(root, q)
	code(t, err, "invalid_request")
	q.Cursor = ""
	q.At = "2026-01-02T00:01:00+01:00"
	empty, err := GetHistory(root, q)
	if err != nil || empty.Position != nil || empty.State != nil {
		t.Fatal(empty, err)
	}
	q.StationID = "1"
	for _, at := range []string{"2026-01-02T00:01:00+24:00", "2026-01-02T00:01:00+00:60", "2026-01-02T00:01:00"} {
		q.At = at
		_, err = GetHistory(root, q)
		code(t, err, "invalid_request")
	}
	q.At = "2026-02-01T00:00:00+01:00"
	_, err = GetHistory(root, q)
	code(t, err, "outside_coverage")
	q.At = ""
	q.StatusID = prepared(t, root, bicing.StatusVersion, "2026-02")
	_, err = GetHistory(root, q)
	code(t, err, "incompatible_snapshots")
	q.StatusID = id
	_, err = GetHistory(root, q)
	code(t, err, "unsupported_edition")
	if err = os.WriteFile(filepath.Join(root, id, "archive.7z"), []byte("tEst"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = GetEvidence(root, Lookup{page.EvidenceID})
	code(t, err, "digest_mismatch")
}
