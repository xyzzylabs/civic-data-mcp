package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestCombinedCatalogueSeparatesEvidence(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	v, err := reconcile([]portals.Seed{{Portal: "barcelona", DatasetID: "a", Route: "metadata"}, {Portal: "barcelona", DatasetID: "b", Route: "metadata"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.expand(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	v.get(key{"barcelona", "a"}).Snapshots = []string{strings.Repeat("a", 64)}
	r := v.finish()
	receipt, err := v.install(t.Context(), store, r)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Stats.Status["local_rows"] != 1 || receipt.Stats.Status["metadata_only"] != 1 || receipt.Stats.Status["unscanned"] == 0 || receipt.Stats.Profiles != 0 {
		t.Fatal(receipt)
	}
	for _, status := range []string{"local_rows", "metadata_only", "unscanned"} {
		page, err := portalcatalog.Search(t.Context(), store, portalcatalog.Query{CatalogID: receipt.CatalogID, Status: status})
		if err != nil || page.Total != receipt.Stats.Status[status] {
			t.Fatal(page, err)
		}
		for _, h := range page.Datasets {
			if h.CaptureID != "" || h.Rows != 0 || len(h.Modes) != 0 || h.CheckedAt != "" {
				t.Fatal(h)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "bad-sources.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	w, err := reconcile(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if w.expand(t.Context(), dir) == nil {
		t.Fatal("accepted unknown catalogue")
	}
}
