package integration_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func packPath(t *testing.T, name string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("../internal/packs", name))
	check(t, err)
	return p
}

func TestUniversalMetadata(t *testing.T) {
	bin, store := universalBin(t), t.TempDir()
	bcn, vic := packPath(t, "barcelona.json"), packPath(t, "catalonia/vic.json")
	bare := openUniversal(t, bin, store, []string{"discovery"})
	noise := object{"query": "шум", "language": "ru"}
	if len(bare.call(t, "list_cities", object{})["cities"].([]any)) != 0 || bare.call(t, "search_datasets", noise)["total"] != 0.0 {
		t.Fatal("unselected regional catalog visible")
	}
	chosen := openUniversal(t, bin, store, []string{"discovery", "catalonia"}, "-pack", vic, "-pack", bcn)
	cities := chosen.call(t, "list_cities", object{})
	if cities["default_city"] != "vic" || len(cities["cities"].([]any)) != 2 {
		t.Fatal("pack order lost")
	}
	if chosen.call(t, "search_datasets", noise)["total"] != 1.0 {
		t.Fatal("missing regional synonym")
	}
	got := chosen.call(t, "list_catalonia_municipalities", object{})["municipalities"].([]any)
	if len(got) != 1 || got[0].(object)["city"] != "vic" {
		t.Fatal("unselected municipalities leaked")
	}
	custom := packPath(t, "../../examples/xema-points.json")
	one := openUniversal(t, bin, store, []string{"discovery"}, "-pack", custom)
	if one.call(t, "discover_sources", object{})["total"] != 1.0 {
		t.Fatal("custom pack not selected")
	}
	if one.call(t, "search_datasets", noise)["total"] != 0.0 {
		t.Fatal("implicit Barcelona aliases")
	}
}

func TestUniversalPackLock(t *testing.T) {
	bin, store, config := universalBin(t), t.TempDir(), t.TempDir()
	pack := filepath.Join(config, "city.json")
	b, err := os.ReadFile(packPath(t, "catalonia/vic.json"))
	check(t, err)
	check(t, os.WriteFile(pack, b, 0600))
	module := filepath.Join(bin, "modules", "civic-discovery")
	run := func(args ...string) ([]byte, error) {
		return exec.CommandContext(t.Context(), filepath.Join(bin, "civic"), args...).Output()
	}
	raw, err := run("-module", module, "-pack", config, "lock_modules")
	check(t, err)
	var lock object
	check(t, json.Unmarshal(raw, &lock))
	if len(lock["packs"].([]any)) != 1 {
		t.Fatal("missing selected pack")
	}
	path := filepath.Join(t.TempDir(), "lock.json")
	check(t, os.WriteFile(path, raw, 0600))
	s := openUniversal(t, bin, store, []string{"discovery"}, "-module-lock", path)
	inv := s.call(t, "list_modules", object{})
	encoded, _ := json.Marshal(inv)
	if bytes.Contains(encoded, []byte(config)) || len(inv["pack_sha256"].([]any)) != 1 {
		t.Fatal("inventory paths or digest")
	}
	// Adding another file must have no effect on a lock already in use.
	check(t, os.WriteFile(filepath.Join(config, "extra.json"), []byte("{}"), 0600))
	if len(s.call(t, "list_cities", object{})["cities"].([]any)) != 1 {
		t.Fatal("directory rescanned")
	}
	reject := func(args ...string) {
		t.Helper()
		if out, err := run(args...); err == nil || len(out) != 0 {
			t.Fatalf("invalid configuration accepted %v", args)
		}
	}
	reject("-module", module, "-pack", config, "schemas")
	reject("-module-lock", path, "-pack", pack, "schemas")
	reject("-pack", pack, "schemas")
	reject("-module", filepath.Join(bin, "modules", "civic-weather"), "-pack", pack, "schemas")
	reject("-module", module, "-pack", pack, "-pack", pack, "schemas")
	reject("-module", module, "-pack", pack, "-pack", packPath(t, "catalonia/vic.json"), "schemas")
	check(t, os.WriteFile(pack, append(b, ' '), 0600))
	reject("-module-lock", path, "schemas")
	res, err := s.client.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_cities", Arguments: object{}})
	check(t, err)
	if !res.IsError || len(res.Content) != 1 || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "pack_changed") {
		t.Fatal("changed pack reached the reader", res.Content)
	}
}

func TestUniversalHostScope(t *testing.T) {
	bin, store, other := universalBin(t), t.TempDir(), t.TempDir()
	s := openUniversal(t, bin, store, []string{"diagnostics", "planner", "native"}, "-module-store", "native="+other)
	cfg := s.call(t, "doctor", object{})["configuration"].(object)
	if cfg["profile"] != "universal" || cfg["online"] != false || !slices.Contains(cfg["tools"].([]any), any("plan_query")) || slices.Contains(cfg["tools"].([]any), any("query_data")) {
		t.Fatal("wrong store capabilities", cfg)
	}
	if len(cfg["registry_sha256"].(string)) != 64 || len(cfg["schema_sha256"].(string)) != 64 {
		t.Fatal("missing fingerprints")
	}
}

// Exercise the nine former Extended contracts against installed public data.
func TestUniversalPackReplay(t *testing.T) {
	root, audit := os.Getenv("CIVIC_DOMAIN_STORE"), os.Getenv("CIVIC_UNIVERSAL_AUDIT")
	if root == "" || audit == "" {
		t.Skip("requires saved Catalan development sources and a 0.33.0 CLI")
	}
	bin := universalBin(t)
	old := filepath.Join(audit, "..", "bin", "0.33.0")
	flags := []string{"-pack", packPath(t, "barcelona.json"), "-pack", packPath(t, "catalonia")}
	s := openUniversal(t, bin, root, []string{"planner", "discovery", "native", "evidence", "diagnostics", "spatial"}, flags...)
	compare := func(op string, q object) object {
		t.Helper()
		got := s.call(t, op, q)
		prev := cli(t, old, root, q, op)
		if op == "plan_query" && got["status"] == "ready" {
			if len(got["plan_id"].(string)) != 64 {
				t.Fatal("missing plan pin")
			}
			delete(got, "plan_id")
			for _, item := range got["sources"].([]any) {
				src := item.(object)
				if src["source_url"] == nil || src["access_date"] == nil || len(src["input_sha256"].(string)) != 64 {
					t.Fatal("missing source citation")
				}
				for _, key := range []string{"source_url", "access_date", "input_sha256"} {
					delete(src, key)
				}
			}
		}
		if op == "doctor" {
			delete(got, "configuration")
			delete(prev, "configuration")
		}
		if !reflect.DeepEqual(got, prev) {
			t.Fatalf("%s changed on the selected releases", op)
		}
		return got
	}
	if len(compare("list_cities", object{})["cities"].([]any)) != 15 {
		t.Fatal("missing cities")
	}
	compare("discover_sources", object{"city": "Vic"})
	compare("search_datasets", object{"query": "шум", "language": "ru"})
	find := func(year string) any {
		got := compare("search_datasets", object{"query": "centros educativos", "language": "es", "city": "Badalona", "edition_year": year})
		return got["matches"].([]any)[0].(object)["editions"].([]any)[0].(object)["snapshot_id"]
	}
	first, last := find("2024"), find("2026")
	replay := func(result object) { t.Helper(); compare("get_evidence", object{"evidence_id": result["evidence_id"]}) }
	replay(compare("describe_dataset", object{"snapshot_id": first}))
	replay(compare("query_data", object{"snapshot_id": first, "limit": 2}))
	replay(compare("diff_versions", object{"before_snapshot_id": first, "after_snapshot_id": last}))
	var q object
	readPortalFixture(t, "../examples/vic-join.json", &q)
	plan := compare("plan_query", q)
	if plan["status"] != "ready" || plan["tool"] != "join_sources" {
		t.Fatal("missing municipal plan")
	}
	direct := compare("join_sources", plan["arguments"].(object))
	replay(direct)
	answer := s.call(t, "answer_query", q)
	reviewed := s.call(t, "execute_plan", object{"request": q, "plan_id": answer["plan_id"]})
	for _, result := range []object{answer, reviewed} {
		if result["status"] != "completed" || result["evidence_id"] != direct["evidence_id"] || !reflect.DeepEqual(result["result"], direct) || answer["result_sha256"] != result["result_sha256"] {
			t.Fatal("workflow changed the underlying result")
		}
	}
	compare("doctor", object{"namespace": "root", "limit": 1, "verify": true})
	t.Run("different roots", func(t *testing.T) {
		p := openUniversal(t, bin, root, []string{"planner", "spatial"}, "-pack", packPath(t, "catalonia/vic.json"), "-module-store", "spatial="+t.TempDir())
		v := p.call(t, "plan_query", q)
		if v["status"] != "blocked" || v["arguments"] != nil || v["issues"].([]any)[0].(object)["code"] != "tool_required" {
			t.Fatal("unreachable plan", v["issues"])
		}
		if a := p.call(t, "answer_query", q); a["status"] != "blocked" || a["result"] != nil {
			t.Fatal("answer crossed the store boundary")
		}
	})
}
