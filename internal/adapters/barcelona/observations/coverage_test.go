package observations

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

func TestVerifiedObservationReceipt(t *testing.T) {
	ctx, dir, root := t.Context(), t.TempDir(), t.TempDir()
	if err := fixture.Write(dir, fixture.Rows); err != nil {
		t.Fatal(err)
	}
	s, err := snapshot.Import(root, filepath.Join(dir, "inputs.json"), filepath.Join(dir, fixture.Stem+".zip"), "2026-01", noise.Profile)
	if err != nil {
		t.Fatal(err)
	}
	r, err := GetCoverage(ctx, root, Request{SnapshotID: s.ID, Start: "2026-01-02T00:00:00+01:00", End: "2026-01-02T02:00:00+01:00", Timezone: noise.Zone, Grain: "hour"})
	if err != nil || r.Rows != 4 || r.OccupiedIDHours != 3 {
		t.Fatal(r, err)
	}
	receipt, err := GetEvidence(ctx, root, Lookup{EvidenceID: r.EvidenceID})
	if err != nil || receipt.Result == nil || !reflect.DeepEqual(*receipt.Result, r) || receipt.History != nil || receipt.SnapshotID != r.SnapshotID {
		t.Fatal(receipt, err)
	}
	id := r.EvidenceID
	r.EvidenceID = ""
	b, err := json.Marshal(r)
	if err != nil || snapshot.Hash(b) != receipt.ResultSHA256 {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"wx1." + strings.TrimPrefix(id, "ev1."), "loc1.invalid", "mob1.unknown", "jn1.unknown", strings.Replace(id, ".24.26.", ".24.27.", 1), strings.Repeat("x", 2049),
	} {
		got, err := GetEvidence(ctx, root, Lookup{EvidenceID: bad})
		var why *snapshot.Error
		if !errors.As(err, &why) || why.Code != "evidence_unavailable" || got.Result != nil || got.History != nil {
			t.Fatal(bad, err)
		}
	}
}

func TestCancellationBeforeObservationRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := GetCoverage(ctx, "", Request{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := GetHistory(ctx, "", HistoryRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := GetEvidence(ctx, "", Lookup{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
