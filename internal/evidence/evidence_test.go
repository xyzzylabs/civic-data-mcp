package evidence_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/evidence"
	"github.com/xyzzylabs/civic-data-mcp/internal/native"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func expectCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

func TestScopeAndRequestValidation(t *testing.T) {
	root := t.TempDir()
	digest := strings.Repeat("a", 64)
	id := func(tool, raw string) string {
		return "mob1." + tool + "." + base64.RawURLEncoding.EncodeToString([]byte(raw)) + "." + digest
	}
	for _, bad := range []string{"", "..", "ds1.bad", "tbl1.bad", "dif1.bad", "jn1.bad", "wx1.bad", "mob1.bad", id("prepare_dataset", "{}"), strings.Repeat("x", 2049)} {
		_, err := evidence.GetEvidence(t.Context(), root, evidence.Lookup{EvidenceID: bad})
		expectCode(t, err, "evidence_unavailable")
	}
	for _, name := range []string{"read_traffic", "read_mobility_gauges", "read_mobility_flows"} {
		_, err := evidence.GetEvidence(t.Context(), root, evidence.Lookup{EvidenceID: id(name, `{"path":"other"}`)})
		expectCode(t, err, "invalid_request")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := evidence.GetEvidence(ctx, root, evidence.Lookup{EvidenceID: "ds1.bad"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestNativeReceiptParity(t *testing.T) {
	root, inputs := t.TempDir(), t.TempDir()
	const file = "transit_relacio_trams.csv"
	const body = "Tram,Descripció,Coordenades\n001,alpha,1\n002,beta,2\n"
	adapter, ok := tabular.Adapter(file)
	if !ok {
		t.Fatal("missing fixture adapter")
	}
	pin := snapshot.Pin{File: file, Synthetic: true, SHA256: snapshot.Hash([]byte(body))}
	spec, err := json.Marshal(map[string]any{"access_date": "2026-12-18", "inputs": []snapshot.Pin{pin}})
	if err != nil {
		t.Fatal(err)
	}
	input, manifest := filepath.Join(inputs, file), filepath.Join(inputs, "pins.json")
	if err := os.WriteFile(input, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, spec, 0600); err != nil {
		t.Fatal(err)
	}
	src, err := snapshot.Import(root, manifest, input, "", adapter)
	if err != nil {
		t.Fatal(err)
	}
	d, err := native.DescribeDataset(root, native.DatasetRequest{SnapshotID: src.ID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := native.QueryData(root, native.DataRequest{SnapshotID: src.ID, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	diff, err := native.DiffVersions(root, native.DiffRequest{BeforeID: src.ID, AfterID: src.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{d.EvidenceID, page.EvidenceID, diff.EvidenceID} {
		local, err := native.GetEvidence(root, id)
		if err != nil {
			t.Fatal(err)
		}
		replay, err := evidence.GetEvidence(t.Context(), root, evidence.Lookup{EvidenceID: id})
		if err != nil {
			t.Fatal(err)
		}
		a, err := json.Marshal(local)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(replay)
		if err != nil || string(a) != string(b) || replay.EvidenceID != id || replay.SnapshotID != src.ID {
			t.Fatalf("receipt changed for %s", id)
		}
		bad := id[:len(id)-64] + strings.Repeat("0", 64)
		_, err = evidence.GetEvidence(t.Context(), root, evidence.Lookup{EvidenceID: bad})
		expectCode(t, err, "evidence_unavailable")
	}
}
