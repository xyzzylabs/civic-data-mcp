package integration_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestPortalServiceStdio(t *testing.T) {
	bin, store := binaries(t), t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(bin, "civic-data-mcp"), "-store", store, "-online")
	client := mcp.NewClient(&mcp.Implementation{Name: "portal-test", Version: "1"}, nil)
	s, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	check(t, err)
	defer s.Close()
	call := func(t *testing.T, name string, args object, wantErr bool) object {
		t.Helper()
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		check(t, err)
		if res.IsError != wantErr {
			t.Fatalf("%s unexpected response: %.250s", name, res.Content[0].(*mcp.TextContent).Text)
		}
		if wantErr {
			return nil
		}
		var fallback object
		check(t, json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &fallback))
		if !reflect.DeepEqual(fallback, res.StructuredContent) {
			t.Fatalf("%s MCP payload mismatch", name)
		}
		return fallback
	}
	dir := call(t, "list_portals", object{}, false)
	if len(dir["portals"].([]any)) != len(portals.Names()) || !reflect.DeepEqual(dir, cli(t, bin, store, object{}, "-online", "list_portals")) {
		t.Fatal(dir)
	}
	for _, bad := range []object{
		{"portal": "unknown", "dataset_id": "abc"},
		{"portal": "generalitat", "dataset_id": "../test"},
		{"portal": "diba", "dataset_id": "https://example.org"},
		{"portal": "generalitat", "dataset_id": "abcd-efgh", "sql": "select 1"},
		{"portal": "barcelona", "dataset_id": "test", "limit": 21},
		{"portal": "reus", "dataset_id": "abc", "group_by": "any"},
		{"portal": "generalitat", "dataset_id": "abcd-efgh", "group_by": "x,count(*)"},
	} {
		call(t, "query_portal", bad, true)
	}
	call(t, "browse_portal", object{"portal": "barcelona", "columns": []string{"field"}}, true)
	call(t, "replay_portal", object{"capture_id": "../escape"}, true)
	call(t, "profile_portal", object{"capture_ids": []string{"../escape"}}, true)
	call(t, "join_portals", object{"left": object{"capture_ids": []string{}}, "right": object{"capture_ids": []string{}}, "grain": "minute"}, true)
	if os.Getenv("CIVIC_PORTAL_LIVE") != "1" {
		return
	}
	for _, tc := range []struct {
		portal, keywords, id, rid string
		filters                   map[string]string
		columns                   []string
	}{
		{"cnmc", "Precios diarios", "6ac09cba-a104-449d-979e-1ca63a797f6f", "3b60baeb-a422-4b6d-a35f-af748adefcb1", map[string]string{}, nil},
		{"renfe", "Rodalies", "8bdd06a5-f7f6-4f21-9cb6-b76f39842726", "dd090aa2-7b8d-45ab-97c2-bf70653bc117", map[string]string{}, nil},
		{"valencia", "pobreza", "748cc8ac-9834-441f-a3e7-3fd7a434ba9a", "f37e1904-8467-4ed0-bf42-b9fbffe53723", map[string]string{}, nil},
		{"fgc", "GTFS", "gtfs_stops", "", map[string]string{"wheelchair_boarding": "1"}, []string{"stop_id", "stop_name"}},
		{"sncf", "gares", "liste-des-gares", "", map[string]string{"commune": "PERPIGNAN"}, nil},
		{"occitanie", "gares", "gares-routieres-autocar-en-occitanie", "", map[string]string{}, nil},
		{"ine", "IPC", "24078", "", map[string]string{"nult": "4"}, nil},
		{"ree", "demanda", "dem1", "", map[string]string{"year": "2025"}, nil},
		{"miteco", "gasolineras", "estaciones-terrestres", "", map[string]string{"municipality": "Barcelona"}, nil},
		{"sepe", "paro", "paro", "", map[string]string{"municipality_code": "08019", "month": "2025-04"}, []string{"month", "municipality_code", "total"}},
		{"barcelona", "arbrat", "99ce00b1-36ab-4e06-b1bc-c60c5f7a811d", "23076aaa-4f0e-4045-b4e5-61d5e651b5a6", map[string]string{"codi": "0000024AR"}, []string{"codi", "nom_districte"}},
		{"port", "molls", "3670d87e-6fa0-442e-bb65-a16365de04a2", "1f24c14c-ef72-4734-9584-639610d54081", map[string]string{}, []string{"CODALINEACIO", "NOMALINEACIO"}},
		{"generalitat", "qualitat aire", "tasf-thgu", "", map[string]string{"municipi": "Vic"}, []string{"municipi", "data", "contaminant"}},
		{"aoc", "bicibox", "e1bcf33c-3228-4b65-af1b-f0a0d017ef84", "e0c9410e-891f-4f83-950e-efa0d3cfd527", map[string]string{"Id": "62"}, []string{"Id", "Municipi"}},
		{"girona", "jocs", "9397f89d-ff15-4318-8d38-a87e0c1329db", "649688ba-d581-4d15-8a0b-9391a6ecca21", map[string]string{"TIPUS": "JI"}, []string{"TIPUS", "lon", "lat"}},
		{"idescat", "pmh", "pmh/446/477/mun", "", map[string]string{"MUN": "251207", "YEAR": "2025"}, nil},
		{"diba", "municipis", "feb935b6-3b06-466d-9b38-aac1dbf9cba9", "", map[string]string{"ine": "08019"}, []string{"ine", "municipi_nom"}},
		{"reus", "biblioteques", "ee3fc4d9-71b2-474f-a97e-93ba6898b164", "f90c72e7-4e93-48ec-bb20-a02993070943", map[string]string{"_id": "1"}, []string{"ID", "NOM"}},
	} {
		t.Run(tc.portal, func(t *testing.T) {
			search := call(t, "browse_portal", object{"portal": tc.portal, "query": tc.keywords, "limit": 3}, false)
			if search["total"].(float64) < 1 {
				t.Fatal("empty search")
			}
			q := object{"portal": tc.portal, "dataset_id": tc.id, "limit": 3}
			if tc.rid != "" {
				q["resource_id"] = tc.rid
			}
			meta := call(t, "describe_portal_dataset", q, false)
			if len(meta["datasets"].([]any)) == 0 {
				t.Fatal("empty description")
			}
			q["filters"] = tc.filters
			if len(tc.columns) > 0 {
				q["columns"] = tc.columns
			}
			page := call(t, "query_portal", q, false)
			if rows, ok := page["rows"].([]any); !ok || len(rows) == 0 {
				t.Fatal("empty query")
			}
			if tc.portal == "sepe" {
				row := page["rows"].([]any)[0].(object)
				if page["total"] != 1.0 || row["municipality_code"] != "08019" || row["month"] != "2025-04" || row["total"] == "" {
					t.Fatal("incorrect municipal selection")
				}
			}
			if tc.portal == "idescat" {
				for _, v := range page["rows"].([]any) {
					if v.(object)["MUN_label"] != "Lleida" || v.(object)["MUN"] != "251207" {
						t.Fatal("wrong municipality")
					}
				}
			}
			capture := call(t, "capture_portal", q, false)
			lookup := object{"capture_id": capture["capture_id"]}
			if !reflect.DeepEqual(cli(t, bin, store, lookup, "replay_portal"), capture) {
				t.Fatal("offline CLI replay mismatch")
			}
			delete(capture, "capture_id")
			if !reflect.DeepEqual(page, capture) {
				t.Fatal("MCP capture mismatch")
			}
			t.Logf("%s, %.0f catalogue matches, %d rows, %d response digests", page["mode"], search["total"], len(page["rows"].([]any)), len(page["sources"].([]any)))
		})
	}
}

func TestPortalOfflineReceipts(t *testing.T) {
	dir := os.Getenv("CIVIC_PORTAL_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_PORTAL_AUDIT to the local public portal audit directory")
	}
	bin := binaries(t)
	files, err := filepath.Glob(filepath.Join(dir, "captures", "*.json"))
	check(t, err)
	if len(files) != 7 {
		t.Fatalf("expected pages from seven portals, got %d", len(files))
	}
	compareStdio(t, bin, filepath.Join(dir, "store"), func(call func(string, object) object) {
		for _, file := range files {
			b, err := os.ReadFile(file)
			check(t, err)
			var want object
			check(t, json.Unmarshal(b, &want))
			got := call("replay_portal", object{"capture_id": want["capture_id"]})
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("changed captured page: %s", file)
			}
		}
	})
}
