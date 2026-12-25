package bundle

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
)

func sample(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	build := func(rows string) string {
		dir := t.TempDir()
		if err := fixture.Write(dir, rows); err != nil {
			t.Fatal(err)
		}
		s, err := snapshot.Import(root, filepath.Join(dir, "inputs.json"), filepath.Join(dir, fixture.Stem+".zip"), "2026-01", noise.Profile)
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	d, err := service.DiffVersions(root, service.DiffRequest{BeforeID: build(fixture.Rows), AfterID: build(fixture.Rows + fixture.Rows)})
	if err != nil {
		t.Fatal(err)
	}
	return root, d.EvidenceID
}

func roundTrip(t *testing.T, root, id string, count int) Summary {
	t.Helper()
	dir := t.TempDir()
	path, restored := filepath.Join(dir, "evidence.zip"), filepath.Join(dir, "restored")
	exported, err := Export(root, id, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(exported.SnapshotIDs) != count {
		t.Fatal(exported)
	}
	got, err := Restore(restored, path)
	if err != nil || !reflect.DeepEqual(exported, got) {
		t.Fatal(got, err)
	}
	receipt, err := service.GetEvidence(restored, service.Lookup{EvidenceID: id})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(receipt)
	if err != nil || snapshot.Hash(data) != got.ReceiptSHA256 {
		t.Fatal("replay mismatch", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("ZIP bytes=%d snapshots=%d result=%s receipt=%s", info.Size(), count, got.ResultSHA256, got.ReceiptSHA256)
	return got
}

func TestRoundTrip(t *testing.T) {
	root, id := sample(t)
	s := roundTrip(t, root, id, 2)
	d, err := service.DiffVersions(root, service.DiffRequest{BeforeID: s.SnapshotIDs[0], AfterID: s.SnapshotIDs[0]})
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, root, d.EvidenceID, 1)
	dir := t.TempDir()
	path := filepath.Join(dir, "portable.zip")
	if _, err := Export(root, id, path); err != nil {
		t.Fatal(err)
	}
	if _, err := Export(root, id, path); err == nil {
		t.Fatal("overwrote an existing archive")
	}
	if _, err := Restore(root, path); err == nil {
		t.Fatal("overwrote an existing store")
	}
	if _, err := Restore(filepath.Join(dir, "new"), path); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, s.SnapshotIDs[1], "archive.zip")
	if err := os.Chmod(src, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("altered"), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "broken.zip")
	if _, err := Export(root, id, out); err == nil {
		t.Fatal("exported corrupted snapshot")
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial ZIP")
	}
}

func TestInvalidArchives(t *testing.T) {
	root, id := sample(t)
	path := filepath.Join(t.TempDir(), "good.zip")
	if _, err := Export(root, id, path); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	members := map[string][]byte{}
	for _, f := range z.File {
		src, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		members[f.Name], err = io.ReadAll(src)
		src.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []string{"traversal", "symlink", "duplicate", "unknown", "missing", "archive.zip", "hours.json", "manifest.json", "forged_receipt", "invalid_ID"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "bad.zip")
			var buf bytes.Buffer
			w := zip.NewWriter(&buf)
			write := func(name string, b []byte, link bool) {
				h := &zip.FileHeader{Name: name}
				if link {
					h.SetMode(os.ModeSymlink | 0777)
				}
				dst, err := w.CreateHeader(h)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = dst.Write(b); err != nil {
					t.Fatal(err)
				}
			}
			forged := []byte("{}")
			for name, data := range members {
				if strings.HasSuffix(name, "/"+tc) {
					data = []byte("changed")
				}
				if name == "bundle.json" {
					switch tc {
					case "forged_receipt", "invalid_ID":
						var s Summary
						if err := json.Unmarshal(data, &s); err != nil {
							t.Fatal(err)
						}
						if tc == "forged_receipt" {
							s.ReceiptSHA256 = snapshot.Hash(forged)
						} else {
							s.SnapshotIDs[0] = "../escaped"
						}
						data, err = json.Marshal(s)
						if err != nil {
							t.Fatal(err)
						}
					}
				}
				if name == "receipt.json" {
					switch tc {
					case "traversal":
						name = "../escaped"
					case "duplicate":
						write(name, data, false)
					case "unknown":
						write("unrelated", data, false)
					case "missing":
						continue
					case "forged_receipt":
						data = forged
					}
				}
				write(name, data, tc == "symlink" && name == "receipt.json")
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(dir, "store")
			if _, err := Restore(out, path); err == nil {
				t.Fatal("invalid archive accepted")
			}
			files, err := os.ReadDir(dir)
			if err != nil || len(files) != 1 || files[0].Name() != "bad.zip" {
				t.Fatal("unexpected output or leftover files", files, err)
			}
		})
	}
}
