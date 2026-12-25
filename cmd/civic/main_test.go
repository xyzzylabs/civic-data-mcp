package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

func TestOperatorChecks(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	if err := fixture.Write(dir, fixture.Rows); err != nil {
		t.Fatal(err)
	}
	archive, manifest := filepath.Join(dir, fixture.Stem+".zip"), filepath.Join(dir, "inputs.json")
	args := []string{"-store", root, "import", "-archive", archive, "-manifest", manifest, "-month", "2026-01"}
	invoke := func(want string) any {
		t.Helper()
		v, err := run(args, strings.NewReader(""))
		var e *snapshot.Error
		if want == "" && err == nil {
			return v
		}
		if !errors.As(err, &e) || e.Code != want {
			t.Fatalf("want %q got %v", want, err)
		}
		return nil
	}
	good := invoke("").(snapshot.Snapshot)
	args[len(args)-1] = "2025-01"
	invoke("unsupported_edition")
	args[len(args)-1] = "2026-01"
	b, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	b[0] ^= 1
	if err = os.WriteFile(archive, b, 0600); err != nil {
		t.Fatal(err)
	}
	invoke("digest_mismatch")
	if err = os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	invoke("missing_file")
	b, err = os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var pins struct {
		Date   string         `json:"access_date"`
		Inputs []snapshot.Pin `json:"inputs"`
	}
	if err = json.Unmarshal(b, &pins); err != nil {
		t.Fatal(err)
	}
	pins.Inputs = append(pins.Inputs, pins.Inputs[0])
	b, err = json.Marshal(pins)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(manifest, b, 0600); err != nil {
		t.Fatal(err)
	}
	invoke("ambiguous_edition")
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != good.ID {
		t.Fatalf("unexpected store state %v %v", entries, err)
	}
	if _, _, err = snapshot.Load(root, good.ID); err != nil {
		t.Fatal(err)
	}
}

func TestArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"-store", "x", "import"}, {"-store", "x", "get_coverage", "extra"}, {"get_evidence"}, {"-store", "x", "unknown"}, {"-bad"}} {
		if _, err := run(args, strings.NewReader("{}")); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestWeatherSourceDescription(t *testing.T) {
	got, err := run([]string{"xema-source", "2026-03"}, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	p := got.(snapshot.Pin)
	if p.SHA256 != "" || p.File != "xema-2026-03.json" || !strings.Contains(p.URL, "2026-02-28T23") || !strings.Contains(p.URL, "2026-03-31T22") {
		t.Fatal(p)
	}
	if _, err := run([]string{"xema-source", "March"}, strings.NewReader("")); err == nil {
		t.Fatal("expected invalid month")
	}
}
