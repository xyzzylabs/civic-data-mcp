package portaljoin

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
)

func TestPackJoinValidation(t *testing.T) {
	dir := t.TempDir()
	const raw = `[{"code":"01","value":0,"observed":"2001-02-01"},{"code":"02","value":null,"observed":"2001-02-02"}]
`
	path := filepath.Join(dir, "readings.json")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := packs.Import(dir, "../../examples/packs/local-pack.json", "readings", path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	p, err := Profile(ctx, dir, ProfileRequest{SnapshotID: s.ID})
	if err != nil || p.Scope.Pack == nil || p.Scope.Pack.SHA256 != snapshot.Hash([]byte(raw)) || p.Time.Selected == nil || p.Time.Selected.Kind != "day" {
		t.Fatal(p, err)
	}
	for _, q := range []ProfileRequest{{SnapshotID: s.ID, TableID: s.ID}, {SnapshotID: s.ID, CaptureIDs: []string{s.ID}}, {SnapshotID: s.ID, FullCube: true}, {SnapshotID: "../escape"}} {
		if _, err := Profile(ctx, dir, q); err == nil {
			t.Fatal(q)
		}
	}
	q := Request{Left: Input{SnapshotID: s.ID}, Right: Input{SnapshotID: s.ID}, Grain: "day"}
	if _, err := Join(ctx, dir, q); err == nil {
		t.Error("allowed implicit self-join")
	}
	q.UniquePairs = true
	q.Grain = "hour"
	var e *snapshot.Error
	if _, err := Join(ctx, dir, q); !errors.As(err, &e) || e.Code != "insufficient_precision" {
		t.Fatal(err)
	}
	budget := len(raw) - 1
	if _, err := readPack(ctx, dir, s.ID, &budget); !errors.As(err, &e) || e.Code != "budget_exceeded" {
		t.Fatal(err)
	}
	file := filepath.Join(dir, s.ID, "source.json")
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(raw+" "), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Profile(ctx, dir, ProfileRequest{SnapshotID: s.ID}); !errors.As(err, &e) || e.Code != "digest_mismatch" {
		t.Fatal(err)
	}
}
