package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
	"github.com/xyzzylabs/civic-data-mcp/internal/replay"
)

func TestReplayCLI(t *testing.T) {
	raw, store := t.TempDir(), t.TempDir()
	if err := fixture.Write(raw, fixture.Rows); err != nil {
		t.Fatal(err)
	}
	src, err := run([]string{"-store", store, "import", "-archive", filepath.Join(raw, fixture.Stem+".zip"), "-manifest", filepath.Join(raw, "inputs.json"), "-month", "2026-01"}, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "coverage.zip")
	query := fmt.Sprintf(`{"snapshot_id":"%s","start":"2026-01-02T00:00:00+01:00","end":"2026-01-02T02:00:00+01:00","timezone":"Europe/Madrid","grain":"hour"}`, src.(snapshot.Snapshot).ID)
	args := []string{"-store", store, "export_replay", "-tool", "get_coverage", "-out", path}
	for _, extra := range [][]string{{"-online"}, {"-pack", "config.json"}, {"-context-store", raw}} {
		if _, err := run(append(extra, args...), strings.NewReader(query)); err == nil {
			t.Fatal("unexpected flag accepted", extra)
		}
	}
	value, err := run(args, strings.NewReader(query))
	if err != nil {
		t.Fatal(err)
	}
	summary := value.(replay.Summary)
	fresh := filepath.Join(t.TempDir(), "new")
	check, err := run([]string{"-store", fresh, "import_replay", "-archive", path, "-sha256", summary.ArchiveSHA256}, strings.NewReader(""))
	if err != nil || check != value {
		t.Fatal(value, check, err)
	}
	if _, err := run([]string{"-store", fresh, "get_coverage"}, strings.NewReader(query)); err != nil {
		t.Fatal(err)
	}
}
