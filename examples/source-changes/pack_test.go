package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
)

func TestSyntheticPack(t *testing.T) {
	pack, err := packs.Load("../packs/local-pack.json")
	if err != nil {
		t.Fatal(err)
	}
	source, ok := pack.Find("readings")
	if !ok {
		t.Fatal("missing synthetic source")
	}
	// Exact readings.json bytes from the synthetic pack fixture, including LF.
	const readings = `[{"code":"01","value":0,"observed":"2001-02-01"},{"code":"02","value":null,"observed":"2001-02-02"}]
`
	dir := t.TempDir()
	path := filepath.Join(dir, source.Input.File)
	if err := os.WriteFile(path, []byte(readings), 0600); err != nil {
		t.Fatal(err)
	}

	verified := func(s packs.Source) digests {
		t.Helper()
		snap, err := snapshot.ImportPinned(dir, path, s.Month, s.Adapter(), s.Input, s.AccessDate)
		if err != nil {
			t.Fatal(err)
		}
		m, _, payload, err := snapshot.LoadSource(dir, snap.ID)
		if err != nil || m.Publisher == "" || m.Publisher != s.Publisher {
			t.Fatal("could not verify the synthetic source")
		}
		return digests{"content": snapshot.Hash(payload), "credit": snapshot.Hash([]byte(m.Publisher))}
	}

	before := verified(source)
	source.Publisher += " (revised)"
	after := verified(source)
	input, err := json.Marshal(map[string]any{
		"schema": "compare_source/v1", "id": "alpha", "coverage": "complete",
		"before": before, "after": after,
	})
	if err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile("example.json")
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if json.Unmarshal(example, &fields) != nil {
		t.Fatal("invalid example")
	}
	canonical, err := json.Marshal(fields)
	if err != nil || !bytes.Equal(input, canonical) {
		t.Fatal("example differs from the verified digests")
	}
	var out bytes.Buffer
	if err := run(nil, bytes.NewReader(example), &out); err != nil ||
		out.String() != `{"schema":"source_change/v1","id":"alpha","kind":"data","coverage":"complete","changes":["credit"]}`+"\n" {
		t.Fatalf("unexpected observation: %v %s", err, out.String())
	}
}
