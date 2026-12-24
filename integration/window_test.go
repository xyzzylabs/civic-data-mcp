package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestIsolatedReader(t *testing.T) {
	base := os.Getenv("CIVIC_WINDOW_RUN")
	if base == "" {
		t.Skip("set CIVIC_WINDOW_RUN to the operator directory")
	}
	bin := filepath.Join(os.Getenv("CIVIC_BIN"), "civic-window")
	view := filepath.Join(base, "view")
	load := func(name string) object {
		b, e := os.ReadFile(filepath.Join(base, name))
		check(t, e)
		var v object
		check(t, json.Unmarshal(b, &v))
		return v
	}
	receipt, mapping := load("receipt.json"), load("mapping.json")
	pin := receipt["view_sha256"].(string)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var logs bytes.Buffer
	command := func(args ...string) *exec.Cmd {
		p := append([]string{pin}, args...)
		cmd := exec.CommandContext(ctx, bin, p...)
		cmd.Dir = view
		cmd.Env = []string{}
		if launcher := os.Getenv("CIVIC_WINDOW_LAUNCH"); launcher != "" {
			cmd = exec.CommandContext(ctx, launcher, append([]string{bin, view}, p...)...)
		}
		cmd.Stderr = &logs
		return cmd
	}
	cliResult := func(method string, args object) object {
		cmd := command(method)
		var trace bytes.Buffer
		cmd.Stderr = &trace
		b, e := json.Marshal(args)
		check(t, e)
		cmd.Stdin = bytes.NewReader(b)
		b, e = cmd.Output()
		check(t, e)
		var v object
		check(t, json.Unmarshal(b, &v))
		if trace.Len() != 0 {
			t.Fatal("unexpected CLI trace")
		}
		return v
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	s, e := client.Connect(ctx, &mcp.CommandTransport{Command: command()}, nil)
	check(t, e)
	defer s.Close()
	inspect := func(raw string) {
		for index, secret := range []string{"private-canary", "https:", "2024-01", "2025-11-01T", base, pin, receipt["mapping_sha256"].(string), mapping["dataset_sha256"].(string)} {
			if strings.Contains(raw, secret) {
				t.Fatalf("visible marker %d", index)
			}
		}
	}
	checkSurface := func(v any) { b, e := json.Marshal(v); check(t, e); inspect(string(b)) }
	list, e := s.ListTools(ctx, nil)
	check(t, e)
	checkSurface(list)
	checkSurface(s.InitializeResult())
	if len(list.Tools) != 2 {
		t.Fatal("unexpected surface")
	}
	for _, op := range list.Tools {
		if op.Name != "list_areas" && op.Name != "read_window" || op.Annotations == nil || !op.Annotations.ReadOnlyHint {
			t.Fatal("unexpected capability")
		}
	}
	resources, e := s.ListResources(ctx, nil)
	if e == nil && len(resources.Resources) > 0 {
		t.Fatal("resources exposed")
	}
	prompts, e := s.ListPrompts(ctx, nil)
	if e == nil && len(prompts.Prompts) > 0 {
		t.Fatal("prompts exposed")
	}
	uri := "file:///private-canary/mapping.json"
	if _, e = s.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri}); e == nil {
		t.Fatal("read resource")
	} else {
		inspect(e.Error())
	}
	call := func(method string, args object, allowed bool) object {
		r, e := s.CallTool(ctx, &mcp.CallToolParams{Name: method, Arguments: args})
		if e != nil {
			inspect(e.Error())
		} else {
			checkSurface(r)
		}
		if !allowed {
			if e == nil && !r.IsError {
				t.Fatal("forbidden request succeeded")
			}
			return nil
		}
		check(t, e)
		if r.IsError || len(r.Content) != 1 {
			t.Fatal("failed read")
		}
		var fallback object
		check(t, json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &fallback))
		if !reflect.DeepEqual(fallback, r.StructuredContent) || !reflect.DeepEqual(fallback, cliResult(method, args)) {
			t.Fatal("CLI and MCP differ")
		}
		return fallback
	}
	a := call("list_areas", object{"offset": 0, "limit": 5}, true)
	id := a["cells"].([]any)[0].(object)["area_id"].(string)
	if a["hours"] != receipt["hours"] || a["areas"] != receipt["areas"] {
		t.Fatal("wrong run")
	}
	// Cross a storage boundary. Confirm a trusted operator can rejoin both keys.
	total := int(a["hours"].(float64))
	start := min(23, total-1)
	v := call("read_window", object{"area_id": id, "start": start, "limit": 96}, true)
	rows := v["rows"].([]any)
	if len(rows) != min(96, total-start) || total > start+96 && v["next_start"] != float64(start+96) {
		t.Fatal("pagination")
	}
	hour := rows[0].(object)["hour_id"].(string)
	private := mapping["hours"].(object)[hour].(object)
	area := mapping["areas"].(object)[id].(object)
	stamp, e := time.Parse(time.RFC3339, private["utc"].(string))
	check(t, e)
	for _, h := range mapping["hours"].(object) {
		stamp2, e := time.Parse(time.RFC3339, h.(object)["utc"].(string))
		check(t, e)
		if stamp2.Before(stamp) {
			stamp = stamp2
		}
	}
	if private["utc"] != stamp.Add(time.Duration(start)*time.Hour).Format(time.RFC3339) || area["source_area_id"] == id || private["source_hour_id"] == hour {
		t.Fatal("bad private link")
	}
	for _, method := range []string{"get_evidence", "search_datasets", "search_calendar", "switch_mode", "private-canary"} {
		call(method, object{"url": uri}, false)
	}
	for _, args := range []object{
		{"area_id": id, "start": 0, "limit": 5, "online": true},
		{"area_id": id, "start": 0, "limit": 5, "path": uri},
		{"area_id": id, "limit": 5},
		{"area_id": "private-canary", "start": 0, "limit": 5},
		{"area_id": id, "start": 0, "limit": 97},
		{"area_id": id, "start": a["hours"], "limit": 1},
	} {
		call("read_window", args, false)
	}
	check(t, s.Close())
	inspect(logs.String())
	if logs.Len() != 0 {
		t.Fatal("unexpected trace")
	}
}
