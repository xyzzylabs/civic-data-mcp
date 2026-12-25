package portals

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func sampleFixture(t *testing.T) (Seed, Result, []byte) {
	t.Helper()
	s, q := expandedSocrata()
	// Catalogue and data whitespace are part of the receipts.
	s.Metadata = append(s.Metadata, '\n')
	data := []byte("[\n" + `{"dia":"2025-04-04"}, {"dia":"2025-04-05"}` + "\n]\n")
	p, body, err := expanded(t.Context(), s, q, func(_ context.Context, u string) (payload, error) {
		return payload{expandedReceipt(u, data), data}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, p, body
}

func requireSampleCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

func TestExpandedStoreRoundTrip(t *testing.T) {
	store := t.TempDir()
	s, p, body := sampleFixture(t)
	id, err := SaveSample(t.Context(), store, s, p, body)
	if err != nil || !snapshot.DigestPattern.MatchString(id) {
		t.Fatal(id, err)
	}
	if again, err := SaveSample(t.Context(), store, s, p, body); err != nil || again != id {
		t.Fatal("duplicate save", again, err)
	}
	dir := filepath.Join(store, sampleDir)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != id+".json" {
		t.Fatal("unexpected sample directory contents", entries, err)
	}
	path := filepath.Join(dir, entries[0].Name())
	for file, mode := range map[string]os.FileMode{dir: 0700, path: 0400} {
		if st, err := os.Stat(file); err != nil || st.Mode().Perm() != mode {
			t.Fatal("incorrect private permissions", st, err)
		}
	}
	var saved sampleFile
	b, err := os.ReadFile(path)
	if err != nil || snapshot.Hash(b) != id || json.Unmarshal(b, &saved) != nil ||
		!bytes.Equal(saved.Metadata, s.Metadata) || !bytes.Equal(saved.Data, body) ||
		len(saved.Seed.Options) != 1 || !reflect.DeepEqual(saved.Seed.Options[0], p.Request) {
		t.Fatal("wrong content identity or byte preservation", err)
	}
	clear(body)
	clear(s.Metadata)
	got, err := ReadSample(t.Context(), store, id)
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Fatal("offline replay differs", err)
	}
	if _, err := Replay(t.Context(), store, Lookup{ID: id}); err == nil {
		t.Fatal("ordinary replay exposed an operator sample")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadSample(ctx, store, id); !errors.Is(err, context.Canceled) {
		t.Fatal("replay ignored cancellation", err)
	}
}

func TestExpandedStoreTampering(t *testing.T) {
	store := t.TempDir()
	s, p, body := sampleFixture(t)
	id, err := SaveSample(t.Context(), store, s, p, body)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(store, sampleDir)
	path := filepath.Join(dir, id+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Recomputing the outer file ID cannot repair an inconsistent receipt,
	// request, catalogue extract or reconstructed result.
	for name, change := range map[string]func(*sampleFile){
		"version":  func(f *sampleFile) { f.Version += "-unknown" },
		"request":  func(f *sampleFile) { f.Request.Offset++ },
		"endpoint": func(f *sampleFile) { f.Source.URL += "&bad=1" },
		"raw":      func(f *sampleFile) { f.Data = append(f.Data, ' ') },
		"metadata": func(f *sampleFile) { f.Metadata = append(f.Metadata, ' ') },
		"result":   func(f *sampleFile) { f.ResultHash = snapshot.Hash(nil) },
		"rows": func(f *sampleFile) {
			f.Data = bytes.ReplaceAll(f.Data, []byte("04-05"), []byte("04-06"))
			f.Source.SHA256 = snapshot.Hash(f.Data)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var rec sampleFile
			if err := json.Unmarshal(b, &rec); err != nil {
				t.Fatal(err)
			}
			change(&rec)
			bad, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			newID := snapshot.Hash(bad)
			if err := os.WriteFile(filepath.Join(dir, newID+".json"), bad, 0400); err != nil {
				t.Fatal(err)
			}
			_, err = ReadSample(t.Context(), store, newID)
			requireSampleCode(t, err, "digest_mismatch")
		})
	}
	// A corrupt pre-existing file at the expected ID must never count as a
	// successful idempotent install.
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(b, ' '), 0400); err != nil {
		t.Fatal(err)
	}
	_, err = ReadSample(t.Context(), store, id)
	requireSampleCode(t, err, "digest_mismatch")
	if _, err := SaveSample(t.Context(), store, s, p, body); err == nil {
		t.Fatal("trusted a corrupt pre-existing sample")
	}
}

func TestExpandedStoreGuards(t *testing.T) {
	store := t.TempDir()
	s, p, body := sampleFixture(t)
	bad := p
	bad.Rows = nil
	_, err := SaveSample(t.Context(), store, s, bad, body)
	requireSampleCode(t, err, "invalid_request")
	bad = p
	bad.Sources = p.Sources[:1]
	_, err = SaveSample(t.Context(), store, s, bad, body)
	requireSampleCode(t, err, "invalid_request")
	_, err = ReadSample(t.Context(), store, "../file")
	requireSampleCode(t, err, "invalid_request")
	_, err = ReadSample(t.Context(), store, snapshot.Hash(nil))
	requireSampleCode(t, err, "sample_not_found")

	id, err := SaveSample(t.Context(), store, s, p, body)
	if err != nil {
		t.Fatal(err)
	}
	// Even a valid file must not be read through a symlink.
	other := t.TempDir()
	dest := filepath.Join(other, sampleDir)
	if err := os.Symlink(filepath.Join(store, sampleDir), dest); err != nil {
		t.Fatal(err)
	}
	_, err = ReadSample(t.Context(), other, id)
	requireSampleCode(t, err, "sample_not_found")
	_, err = SaveSample(t.Context(), other, s, p, body)
	requireSampleCode(t, err, "store_error")
	path := filepath.Join(store, sampleDir, id+".json")
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".bak", path); err != nil {
		t.Fatal(err)
	}
	_, err = ReadSample(t.Context(), store, id)
	requireSampleCode(t, err, "sample_not_found")
}
