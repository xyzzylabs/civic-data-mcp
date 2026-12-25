package inventory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Simulate a public local manifest. Discovery reads metadata only, so the
// empty backing files cannot be mistaken for verified measurements.
func TestLocalSearchWithoutRegionalCatalog(t *testing.T) {
	root := t.TempDir()
	query := func(term string) catalog.Result {
		t.Helper()
		got, err := SearchDatasets(t.Context(), root, catalog.Request{Language: "en", Query: term})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if query("noise").Total != 0 || query(catalog.BicingStatusID).Total != 0 || len(catalog.PlanningAliases("en")) != 0 {
		t.Fatal("unconfigured catalog leaked into discovery")
	}
	for _, file := range []string{"first.7z", "second.7z"} {
		m := snapshot.Manifest{DatasetID: catalog.BicingStatusID, Publisher: "Ajuntament de Barcelona", AccessDate: "2025-01-01", Input: snapshot.Pin{File: file, URL: "https://example.org/" + file}}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(root, snapshot.Hash(b))
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]byte{"manifest.json": b, "archive.7z": nil, "index.json": nil} {
			if err = os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	byID := query(catalog.BicingStatusID)
	if byID.Total != 1 || byID.Matches[0].EditionCount != 2 || byID.Matches[0].OriginalTitle != "" {
		t.Fatalf("local ID did not resolve: %+v", byID)
	}
	for _, file := range []string{"first.7z", "second.7z"} {
		byName := query(file)
		if byName.Total != 1 || byName.Matches[0].EditionCount != 1 || byName.Matches[0].Editions[0].File != file {
			t.Fatalf("wrong local filename: %+v", byName)
		}
	}
	if query("bike availability").Total != 0 {
		t.Fatal("unconfigured alias leaked into search")
	}
}
