package integration_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Each invocation starts a new server. Compare both MCP representations
// against the CLI payload for exactly the same arguments and store.
func compareStdio(t *testing.T, bin, store string, run func(func(string, object) object)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	// The session spans several CLI replays. Give each MCP operation its
	// own deadline so earlier calls cannot consume the next one’s budget.
	cmd := exec.CommandContext(t.Context(), filepath.Join(bin, "civic-data-mcp"), "-store", store)
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "civic-test", Version: "1"}, nil)
	s, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	check(t, err)
	defer func() {
		if err := s.Close(); err != nil || cmd.ProcessState == nil || !cmd.ProcessState.Success() {
			t.Errorf("stdio shutdown: %v, state %v", err, cmd.ProcessState)
		}
	}()
	run(func(name string, args object) object {
		t.Helper()
		callCtx, stop := context.WithTimeout(t.Context(), time.Minute)
		defer stop()
		res, err := s.CallTool(callCtx, &mcp.CallToolParams{Name: name, Arguments: args})
		check(t, err)
		if res.IsError || len(res.Content) != 1 {
			data, _ := json.Marshal(res.Content)
			t.Fatalf("%s: unexpected tool content %s", name, data)
		}
		var fallback object
		check(t, json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &fallback))
		want := cli(t, bin, store, args, name)
		if !reflect.DeepEqual(res.StructuredContent, want) || !reflect.DeepEqual(fallback, want) {
			t.Fatalf("%s: CLI, structured MCP and text results differ", name)
		}
		return want
	})
}

func TestCatalogStdio(t *testing.T) {
	compareStdio(t, binaries(t), t.TempDir(), func(call func(string, object) object) {
		for _, q := range []struct{ lang, noise, availability string }{
			{"en", "noise", "bike availability"},
			{"es", "ruido", "disponibilidad de bicicletas"},
			{"ca", "soroll", "disponibilitat de bicicletes"},
		} {
			for term, want := range map[string]string{q.noise: "xarxasoroll-equipsmonitor-dades", q.availability: "estat-estacions-bicing"} {
				got := call("search_datasets", object{"language": q.lang, "query": term})
				if got["total"] != 1.0 || got["matches"].([]any)[0].(object)["original_name"] != want {
					t.Fatalf("unexpected %s search result: %v", term, got)
				}
			}
			got := call("search_datasets", object{"language": q.lang, "query": "bicing"})
			if got["total"] != 2.0 || got["ambiguous"] != true {
				t.Fatalf("expected both Bicing feeds: %v", got)
			}
		}
	})
}

func importBicing(t *testing.T, bin, store, kind, csv string) string {
	t.Helper()
	dir := t.TempDir()
	stem := "2026_01_Gener_BicingNou_" + kind
	check(t, os.WriteFile(filepath.Join(dir, stem+".csv"), []byte(csv), 0600))
	cmd := exec.CommandContext(t.Context(), "bsdtar", "-cf", stem+".7z", "--format=7zip", stem+".csv")
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	check(t, cmd.Run())
	path := filepath.Join(dir, stem+".7z")
	archive, err := os.ReadFile(path)
	check(t, err)
	pin := object{"file": stem + ".7z", "synthetic": true, "sha256": fmt.Sprintf("%x", sha256.Sum256(archive))}
	manifest := filepath.Join(dir, "inputs.json")
	b, err := json.Marshal(object{"access_date": "2026-02-01", "inputs": []object{pin}})
	check(t, err)
	check(t, os.WriteFile(manifest, b, 0600))
	result := cli(t, bin, store, nil, "import", "-archive", path, "-month", "2026-01", "-manifest", manifest)
	check(t, os.Remove(path))
	return result["snapshot_id"].(string)
}

func TestBicingStdio(t *testing.T) {
	if _, err := exec.LookPath("bsdtar"); err != nil {
		t.Skip("synthetic Bicing archives require bsdtar")
	}
	bin, store := binaries(t), t.TempDir()
	// Station 11 moves after the requested instant. Station 22 stays put.
	start := time.Date(2026, 1, 1, 23, 0, 0, 0, time.UTC).Unix()
	status := importBicing(t, bin, store, "ESTACIONS", fmt.Sprintf(`station_id,num_bikes_available,num_bikes_available_types.mechanical,num_bikes_available_types.ebike,num_docks_available,last_reported,is_charging_station,status,is_installed,is_renting,is_returning,traffic,last_updated,ttl,V1
11,0,0,0,8,%[1]d,TRUE,IN_SERVICE,1,1,1,NA,%[1]d,0,NA
22,4,2,2,4,%[1]d,TRUE,IN_SERVICE,1,1,1,NA,%[1]d,0,NA
11,3,2,1,5,%[2]d,TRUE,IN_SERVICE,1,1,1,NA,%[2]d,0,NA
`, start, start+300))
	info := importBicing(t, bin, store, "INFORMACIO", fmt.Sprintf(`station_id,name,physical_configuration,lat,lon,altitude,address,cross_street,post_code,capacity,is_charging_station,short_name,nearby_distance,x_ride_code_support,rental_uris,is_valet_station,last_updated,ttl,V1
11,"Test, A",ELECTRICBIKESTATION,41.4,2.1,1,NA,NA,NA,8,TRUE,11,1000,TRUE,NA,NA,%[1]d,0,NA
22,"Test, B",ELECTRICBIKESTATION,41.42,2.1,1,NA,NA,NA,8,TRUE,22,1000,TRUE,NA,NA,%[1]d,0,NA
11,"Test, A",ELECTRICBIKESTATION,41.401,2.1,1,NA,NA,NA,8,TRUE,11,1000,TRUE,NA,NA,%[2]d,0,NA
22,"Test, B",ELECTRICBIKESTATION,41.42,2.1,1,NA,NA,NA,8,TRUE,22,1000,TRUE,NA,NA,%[2]d,0,NA
`, start, start+300))
	q := object{"snapshot_id": info, "status_snapshot_id": status, "station_id": "11"}
	var history object
	coverage := replay(t, bin, store, status, "2026-01-02T00:00:00+01:00", "2026-01-02T01:00:00+01:00")
	if coverage["rows"] != 3.0 || coverage["fresh"].(object)["rows"] != 3.0 || coverage["quality"].(object)["zero_bikes"] != 1.0 {
		t.Fatal(coverage)
	}
	compareStdio(t, bin, store, func(call func(string, object) object) {
		q["limit"] = 1
		first := call("get_station_history", q)
		if first["matched_ids"] != 2.0 || first["moved_over_25m"] != 1.0 || first["stable_ids"] != 1.0 || len(first["runs"].([]any)) != 1 || first["next_cursor"] == "" {
			t.Fatalf("unexpected monthly history: %v", first)
		}
		q["cursor"] = first["next_cursor"]
		second := call("get_station_history", q)
		if second["next_cursor"] != "" || second["runs"].([]any)[0].(object)["lat"] != 41.401 {
			t.Fatalf("expected the new coordinates on page two: %v", second)
		}
		delete(q, "cursor")
		delete(q, "limit")
		q["at"] = "2026-01-02T00:02:00+01:00"
		history = call("get_station_history", q)
		if history["state"].(object)["bikes"] != 0.0 || history["position"].(object)["lat"] != 41.4 {
			t.Fatalf("lost zero or selected a future update: %v", history)
		}
		q["at"] = "2026-01-01T23:02:00+00:00"
		if utcResult := call("get_station_history", q); !reflect.DeepEqual(utcResult, history) {
			t.Fatal("equivalent instants diverged")
		}
		q["at"] = "2026-01-02T00:05:00+01:00"
		after := call("get_station_history", q)
		if after["state"].(object)["bikes"] != 3.0 || after["position"].(object)["lat"] != 41.401 || after["evidence_id"] == history["evidence_id"] {
			t.Fatalf("expected changed state at the move: %v", after)
		}
		q["at"] = "2026-01-02T00:20:01+01:00"
		expired := call("get_station_history", q)
		if expired["state"] != nil || expired["position"] != nil {
			t.Fatalf("carried observations past 900 seconds: %v", expired)
		}
		bicing := call("search_datasets", object{"language": "en", "query": "bicing"})
		for _, match := range bicing["matches"].([]any) {
			if match.(object)["edition_count"] != 0.0 {
				t.Fatal("synthetic pins advertised as publisher editions")
			}
		}
	})
	compareStdio(t, bin, store, func(call func(string, object) object) {
		got := call("get_evidence", object{"evidence_id": history["evidence_id"]})
		if got["evidence_id"] != history["evidence_id"] || !reflect.DeepEqual(got["history"], history) {
			t.Fatalf("history changed after restart: %v", got)
		}
	})
}
