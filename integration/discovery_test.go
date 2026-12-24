package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// Exercise the actual installed directory, including captured row evidence,
// through both transports with online access disabled.
func TestCombinedPortalDirectory(t *testing.T) {
	dir := os.Getenv("CIVIC_DISCOVERY_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_DISCOVERY_AUDIT to the full expanded portal audit")
	}
	b, err := os.ReadFile(filepath.Join(dir, "inventory.json"))
	check(t, err)
	var audit struct {
		Receipt portalcatalog.Receipt `json:"combined_catalog"`
		Totals  struct {
			Known int `json:"known"`
			Rows  int `json:"with_rows"`
		} `json:"totals"`
	}
	check(t, json.Unmarshal(b, &audit))
	info := audit.Receipt
	if info.CatalogID == "" || info.Stats.Datasets != audit.Totals.Known || info.Stats.Status["sampled"]+info.Stats.Status["local_rows"] != audit.Totals.Rows {
		t.Fatal(info)
	}
	store := filepath.Join(dir, "store")
	compareStdio(t, binaries(t), store, func(call func(string, object) object) {
		find := func(args object) object {
			args["catalog_id"] = info.CatalogID
			args["limit"] = 1
			r := call("search_portal_catalog", args)
			if r["total"].(float64) < 1 {
				t.Fatal(args)
			}
			return r["datasets"].([]any)[0].(object)
		}
		for _, p := range portals.Names() {
			h := find(object{"portal": p, "status": "sampled"})
			got := call("replay_portal", object{"capture_id": h["capture_id"]})
			if got["portal"] != p || len(got["rows"].([]any)) != int(h["rows"].(float64)) {
				t.Fatal(p, h)
			}
		}
		for _, status := range []string{"blocked", "metadata_only", "local_rows", "empty"} {
			h := find(object{"status": status})
			if h["status"] != status || h["rows"] != 0.0 || len(h["modes"].([]any)) != 0 {
				t.Fatal(h)
			}
		}
		a := find(object{"portal": "sepe", "dataset_id": "paro"})
		b := find(object{"portal": "sepe", "dataset_id": "contratos", "mode": "municipality_time", "with_capture_id": a["capture_id"]})
		got := call("join_portals", b["suggestion"].(object)["join"].(object))
		if got["total_pairs"] != 1.0 {
			t.Fatal(got)
		}
		match := got["matches"].([]any)[0].(object)
		if match["bucket"] != "2025-04" || match["municipality_code"] != "08019" {
			t.Fatal(match)
		}
	})
}
