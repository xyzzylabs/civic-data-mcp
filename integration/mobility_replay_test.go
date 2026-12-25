package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Use the same opt-in private development fixtures as the reader tests.
// The restored store and second server cannot see the original store.
func TestMobilityEvidenceStdioReplay(t *testing.T) {
	if os.Getenv("CIVIC_MOBILITY_STORE") == "" && os.Getenv("CIVIC_MITMS_DAY_STORE") == "" {
		t.Skip("requires April 2024 development mobility or full-day imports")
	}
	bin := binaries(t)
	for _, tc := range []struct {
		env, tool, request, field string
		dependencies              int
	}{
		{"CIVIC_MOBILITY_STORE", "read_mobility_flows", "flows/april-2024", "mobility_flows", 5},
		{"CIVIC_MOBILITY_STORE", "read_traffic", "traffic/segment", "traffic", 9},
		{"CIVIC_MOBILITY_STORE", "read_traffic", "traffic/itineraris", "traffic", 6},
		{"CIVIC_MOBILITY_STORE", "read_mobility_gauges", "gauges/circle", "mobility_gauges", 6},
		{"CIVIC_MITMS_DAY_STORE", "read_mobility_flows", "flows/full-pair", "mobility_flows", 5},
	} {
		root := os.Getenv(tc.env)
		if root == "" {
			continue
		}
		t.Run(tc.request, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("..", "examples", tc.request+".json"))
			check(t, err)
			var q object
			check(t, json.Unmarshal(b, &q))
			result := cli(t, bin, root, q, tc.tool)
			lookup := object{"evidence_id": result["evidence_id"]}
			original := cli(t, bin, root, lookup, "get_evidence")
			if !reflect.DeepEqual(original[tc.field], result) {
				t.Fatal("lookup differs from reader")
			}
			tmp := t.TempDir()
			archive := filepath.Join(tmp, "replay.zip")
			summary := cli(t, bin, root, q, "export_replay", "-tool", tc.tool, "-out", archive)
			fresh := filepath.Join(tmp, "fresh")
			restored := cli(t, bin, fresh, nil, "import_replay", "-archive", archive, "-sha256", summary["archive_sha256"].(string))
			if !reflect.DeepEqual(summary, restored) || summary["dependencies"] != float64(tc.dependencies) {
				t.Fatal("replay receipt changed", summary, restored)
			}
			compareStdio(t, bin, fresh, func(call func(string, object) object) {
				if !reflect.DeepEqual(call("get_evidence", lookup), original) || !reflect.DeepEqual(call(tc.tool, q), result) {
					t.Fatal("fresh server differs")
				}
			})
		})
	}
}
