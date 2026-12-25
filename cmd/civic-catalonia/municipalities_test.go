package main

import (
	"context"
	"errors"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs/catalonia"
)

func TestSupplementalMunicipalities(t *testing.T) {
	if empty, err := municipalities(nil, nil)(t.Context(), "", struct{}{}); err != nil || len(empty.Municipalities) != 0 {
		t.Fatal("unexpected default pack", err)
	}
	files, err := catalonia.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var raws [][]byte
	for _, f := range files {
		b, err := catalonia.Files.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		raws = append(raws, b)
	}
	lib, err := regions.DecodeAll(raws)
	if err != nil {
		t.Fatal(err)
	}
	read := municipalities(lib, raws)
	dir, err := read(t.Context(), "", struct{}{})
	if err != nil || len(files) != len(dir.Municipalities) {
		t.Fatal(files, err)
	}
	codes := map[string]bool{}
	keys := map[string]bool{}
	for i, m := range dir.Municipalities {
		b, err := catalonia.Files.ReadFile(files[i].Name())
		if err != nil || m.SHA256 != snapshot.Hash(b) || m.City+".json" != files[i].Name() || m.City == "barcelona" || codes[m.Code] || len(m.Keys) == 0 {
			t.Fatal(m, err)
		}
		codes[m.Code] = true
		for _, key := range m.Keys {
			if keys[key] {
				t.Fatal("duplicate key", key)
			}
			keys[key] = true
		}
	}
	if !codes["17079"] || !keys["girona-schools-2024"] {
		t.Fatal("missing Girona release")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := read(ctx, "", struct{}{}); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", err)
	}
}
