package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/resources"
)

func TestResourceEvidenceStdio(t *testing.T) {
	store := t.TempDir()
	const data = "year,area,metric,value\n2024,centre,sites,0\n2024,centre,rooms,\n"
	sha := snapshot.Hash([]byte(data))
	check(t, os.WriteFile(filepath.Join(store, sha), []byte(data), 0600))
	payload := `{"schema":"resource-index/v1","catalogs":[{"id":"local","role":"publisher","access_date":"2025-01-03","datasets":[{"id":"places","identifier":"places","title":"Sites and rooms","resources":[{"id":"report","kind":"csv","url":"https://data.example.org/report","capture":{"sha256":"` + sha + `","scope":"file","access_date":"2025-01-03"},"annual":{"series":"inventory","year":"year","group":"area","metric":"metric","value":"value","measures":[{"name":"sites","unit":"count"},{"name":"rooms","unit":"count"}]}}]}]}]}`
	file := filepath.Join(store, "input")
	check(t, os.WriteFile(file, []byte(payload), 0600))
	id, err := resources.Install(t.Context(), store, file, store, "")
	check(t, err)
	q := object{"index_id": id, "groups": []string{"centre"}, "measures": []string{"sites", "rooms"}, "from_year": 2024, "to_year": 2025, "answer_language": "ru"}
	s := openUniversal(t, universalBin(t), store, []string{"resources"})
	prompt, err := s.client.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "compare_annual_counts", Arguments: map[string]string{"question": "How did site counts change?"}})
	check(t, err)
	if len(prompt.Messages) != 1 {
		t.Fatal("missing prompt")
	}
	compareStdio(t, binaries(t), store, func(call func(string, object) object) {
		for _, tc := range []struct {
			name string
			args object
		}{{"audit_resources", object{"index_id": id, "dataset_id": "places"}}, {"answer_panel", q}} {
			result := call(tc.name, tc.args)
			if !reflect.DeepEqual(result, s.call(t, tc.name, tc.args)) {
				t.Fatal("provider and full results differ")
			}
			if tc.name == "answer_panel" {
				rows := result["rows"].([]any)
				if len(rows) != 4 || rows[0].(object)["value"] != 0.0 || rows[1].(object)["state"] != "empty" || rows[2].(object)["state"] != "missing" {
					t.Fatal(result)
				}
				if rows[0].(object)["evidence"].([]any)[0].(object)["file_sha256"] != sha {
					t.Fatal("lost file receipt")
				}
			}
		}
	})
}

// Supply a private store with both the resource inventory and same-store
// portal captures. Pin the expected report separately from the index.
func TestSavedResourceReplay(t *testing.T) {
	root := os.Getenv("CIVIC_RESOURCE_STORE")
	if root == "" {
		t.Skip("set CIVIC_RESOURCE_STORE, CIVIC_RESOURCE_RECEIPT and CIVIC_RESOURCE_SHA256 for a saved replay")
	}
	raw, err := os.ReadFile(os.Getenv("CIVIC_RESOURCE_RECEIPT"))
	check(t, err)
	if snapshot.Hash(raw) != os.Getenv("CIVIC_RESOURCE_SHA256") {
		t.Fatal("receipt pin mismatch")
	}
	var expected resources.ReplayReport
	check(t, json.Unmarshal(raw, &expected))
	report, err := resources.Replay(t.Context(), root, expected.IndexID, root, expected.CatalogID, expected.Listing)
	check(t, err)
	if len(report.Rows) == 0 || !reflect.DeepEqual(report, expected) {
		t.Fatal("sample replay changed")
	}
	t.Logf("datasets %d, counts %v, digest %s", len(report.Rows), report.Counts, report.Digest)
	compareStdio(t, binaries(t), root, func(call func(string, object) object) {
		result := call("audit_resources", object{"index_id": report.IndexID, "catalog_id": report.CatalogID, "changes_only": true, "limit": 20})
		t.Log("reconciled", result["totals"])
		for _, row := range report.Rows {
			if row.Status != "sample_checked" || !row.PublisherListsResource {
				continue
			}
			page := call("audit_resources", object{"index_id": report.IndexID, "catalog_id": report.CatalogID, "dataset_id": row.DatasetID, "limit": 20})
			for {
				for _, record := range page["rows"].([]any) {
					r := record.(object)
					if r["role"] == "publisher" && r["sample"] != nil && r["sample"].(object)["capture_id"] == row.CaptureID {
						return
					}
				}
				if page["next_offset"] == nil {
					t.Fatal("expected current publisher sample")
				}
				page = call("audit_resources", object{"index_id": report.IndexID, "catalog_id": report.CatalogID, "dataset_id": row.DatasetID, "offset": page["next_offset"], "limit": 20})
			}
		}
		t.Fatal("no sample in index")
	})
}
