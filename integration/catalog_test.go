package integration_test

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPortalCatalogReal(t *testing.T) {
	root := os.Getenv("CIVIC_SCAN_AUDIT")
	if root == "" {
		t.Skip("set CIVIC_SCAN_AUDIT to the saved scan directory")
	}
	var receipt struct {
		CatalogID string `json:"catalog_id"`
	}
	readPortalFixture(t, filepath.Join(root, "receipt.json"), &receipt)
	compareStdio(t, binaries(t), filepath.Join(root, "store"), func(call func(string, object) object) {
		for _, mode := range []string{"space_time", "time", "municipality_time", "space", "municipality"} {
			first := call("search_portal_catalog", object{"catalog_id": receipt.CatalogID, "mode": mode, "limit": 1, "include_profile": true, "include_attempts": true})
			ds := first["datasets"].([]any)[0].(object)
			if ds["profile"] == nil || ds["attempts"] == nil || ds["status"] != "sampled" {
				t.Fatal(mode)
			}
			q := object{"catalog_id": receipt.CatalogID, "mode": mode, "with_capture_id": ds["capture_id"], "limit": 1}
			partner := call("search_portal_catalog", q)
			if partner["total"].(float64) != first["total"].(float64)-1 {
				t.Fatal("partner count", mode)
			}
			p := partner["datasets"].([]any)[0].(object)
			suggestion := p["suggestion"].(object)
			if suggestion["needs_radius"] == true {
				q["pair_radius_m"] = 1000
				q["dataset_id"] = p["dataset_id"]
				q["portal"] = p["portal"]
				partner = call("search_portal_catalog", q)
				suggestion = partner["datasets"].([]any)[0].(object)["suggestion"].(object)
			}
			join := suggestion["join"].(object)
			result := call("join_portals", join)
			if result["total_pairs"] == nil || result["result_sha256"] == nil {
				t.Fatal(mode)
			}
			t.Log(mode, ds["dataset_id"], p["dataset_id"], result["total_pairs"])
		}
	})
}
