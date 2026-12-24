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
)

func TestGTFSRTLive(t *testing.T) {
	if os.Getenv("CIVIC_GTFS_LIVE") != "1" {
		t.Skip("set CIVIC_GTFS_LIVE=1 for live operator feeds")
	}
	root, bin := t.TempDir(), binaries(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(bin, "civic-data-mcp"), "-store", root, "-online")
	client := mcp.NewClient(&mcp.Implementation{Name: "rt-live", Version: "1"}, nil)
	s, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	check(t, err)
	defer s.Close()
	call := func(t *testing.T, name string, args object) object {
		t.Helper()
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		check(t, err)
		if res.IsError {
			t.Fatalf("%s: %.250s", name, res.Content[0].(*mcp.TextContent).Text)
		}
		var fallback object
		check(t, json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &fallback))
		if !reflect.DeepEqual(fallback, res.StructuredContent) {
			t.Fatalf("inconsistent %s", name)
		}
		return fallback
	}
	feeds := call(t, "list_gtfs_rt", object{})["feeds"].([]any)
	if len(feeds) != 8 {
		t.Fatal(len(feeds))
	}
	for _, raw := range feeds {
		f := raw.(object)
		t.Run(f["portal"].(string)+"-"+f["alias"].(string), func(t *testing.T) {
			q := object{"portal": f["portal"], "dataset_id": f["alias"], "resource_id": f["resource_id"], "limit": 2}
			meta := call(t, "describe_portal_dataset", q)
			if meta["mode"] != "gtfs_rt_pb" || meta["total"].(float64) < 2 {
				t.Fatal("missing decoded fields")
			}
			page := call(t, "capture_portal", q)
			m := page["realtime"].(object)
			if m["kind"] != f["kind"] || m["encoding"] != "protobuf" || m["fetched_at"] == nil || m["rows"] != page["total"] {
				t.Fatal(m)
			}
			verify := object{"capture_id": page["capture_id"]}
			if !reflect.DeepEqual(page, cli(t, bin, root, verify, "replay_portal")) {
				t.Fatal("live capture differs after restart")
			}
			verify["columns"] = []string{"entity_index", "entity_id"}
			verify["limit"] = 2
			other := call(t, "read_gtfs_rt", verify)
			if other["realtime"].(object)["feed_timestamp"] != m["feed_timestamp"] || other["total"] != page["total"] {
				t.Fatal("saved feed changed")
			}
			t.Logf("entities %v, rows %v, age %v s, %s", m["entities"], m["rows"], m["feed_age_seconds"], m["feed_freshness"])
		})
	}
}

func TestGTFSRTOffline(t *testing.T) {
	dir := os.Getenv("CIVIC_GTFS_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_GTFS_AUDIT to the verified operator directory")
	}
	bin := binaries(t)
	files, err := filepath.Glob(filepath.Join(dir, "captures", "*.json"))
	check(t, err)
	if len(files) != 13 {
		t.Fatalf("incomplete set of captures: %d", len(files))
	}
	compareStdio(t, bin, filepath.Join(dir, "store"), func(call func(string, object) object) {
		directory := call("list_gtfs_rt", object{})
		if len(directory["feeds"].([]any)) != 8 {
			t.Fatal(directory)
		}
		seen := map[string]bool{}
		for _, f := range files {
			var saved object
			b, err := os.ReadFile(f)
			check(t, err)
			check(t, json.Unmarshal(b, &saved))
			args := object{"capture_id": saved["capture_id"]}
			got := call("replay_portal", args)
			if !reflect.DeepEqual(got, saved) {
				t.Fatal(f)
			}
			m := got["realtime"].(object)
			key := got["portal"].(string) + "/" + got["request"].(object)["dataset_id"].(string) + "/" + m["encoding"].(string)
			if seen[key] {
				t.Fatal(key)
			}
			seen[key] = true
			if a, ok := got["next_offset"]; ok {
				args["offset"] = a
				args["limit"] = 1
				args["columns"] = []string{"entity_id", "entity_index"}
				page := call("read_gtfs_rt", args)
				info := page["realtime"].(object)
				if info["source_capture_id"] != saved["capture_id"] || info["feed_age_seconds"] != m["feed_age_seconds"] || page["total"] != got["total"] || len(page["rows"].([]any)[0].(object)) != 2 {
					t.Fatal(key)
				}
				args["filters"] = object{"entity_id": page["rows"].([]any)[0].(object)["entity_id"]}
				delete(args, "offset")
				filtered := call("read_gtfs_rt", args)
				if filtered["total"].(float64) < 1 || filtered["rows"].([]any)[0].(object)["entity_id"] != args["filters"].(object)["entity_id"] {
					t.Fatal(key)
				}
			}
		}
	})
	var inventory struct {
		Combined struct {
			ID string `json:"catalog_id"`
		} `json:"combined_catalog"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "catalog", "inventory.json"))
	check(t, err)
	check(t, json.Unmarshal(b, &inventory))
	compareStdio(t, bin, filepath.Join(dir, "catalog", "store"), func(call func(string, object) object) {
		for _, raw := range call("list_gtfs_rt", object{})["feeds"].([]any) {
			f := raw.(object)
			result := call("search_portal_catalog", object{"catalog_id": inventory.Combined.ID, "portal": f["portal"], "dataset_id": f["dataset_id"], "status": "sampled"})
			if result["total"] != 1.0 {
				t.Fatal("missing or repeated ID", f)
			}
			hit := result["datasets"].([]any)[0].(object)
			if hit["realtime"].(object)["kind"] != f["kind"] || hit["resource_id"] != f["resource_id"] {
				t.Fatal("wrong feed", hit)
			}
			page := call("replay_portal", object{"capture_id": hit["capture_id"]})
			if !reflect.DeepEqual(page["realtime"], hit["realtime"]) {
				t.Fatal("changed metadata")
			}
		}
	})
}
