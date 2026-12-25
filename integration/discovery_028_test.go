package integration_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProfileDiscoveryStdio(t *testing.T) {
	bin := binaries(t)
	for _, profile := range []string{"core", "geo", "transport", "research"} {
		t.Run(profile, func(t *testing.T) {
			store := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, filepath.Join(bin, "civic-data-mcp"), "-store", store, "-profile", profile)
			client := mcp.NewClient(&mcp.Implementation{Name: "profile-test", Version: "1"}, nil)
			s, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
			check(t, err)
			defer s.Close()
			list, err := s.ListTools(ctx, nil)
			check(t, err)
			info := cli(t, bin, store, object{}, "-profile", profile, "doctor")["configuration"].(object)
			names := map[string]bool{}
			for _, name := range info["tools"].([]any) {
				names[name.(string)] = true
			}
			if len(names) != len(list.Tools) || !names["doctor"] {
				t.Fatal(info)
			}
			for _, tool := range list.Tools {
				if !names[tool.Name] {
					t.Fatal(tool.Name)
				}
			}
			if profile == "core" {
				res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "read_traffic", Arguments: object{}})
				if err == nil && !res.IsError {
					t.Fatal("excluded tool was callable")
				}
			}
		})
	}
}

func TestDiscoveryToReaderStdio(t *testing.T) {
	for _, tc := range []struct{ env, lang, term, month, date, tool string }{
		{"CIVIC_MOBILITY_STORE", "ru", "пробки", "2024-04", "", "read_traffic"},
		{"CIVIC_MOBILITY_STORE", "ca", "perfils d'aforament", "2024-04", "", "read_mobility_gauges"},
		{"CIVIC_MITMS_DAY_STORE", "es", "viajes entre distritos", "2024-04", "2024-04-01", "read_mobility_flows"},
		{"CIVIC_TRAFFIC_HISTORY", "en", "ITINERARIS", "2024-06", "", "read_traffic"},
	} {
		t.Run(tc.term, func(t *testing.T) {
			store := os.Getenv(tc.env)
			if store == "" {
				t.Skip("requires April or May–December development inputs")
			}
			bin := binaries(t)
			compareStdio(t, bin, store, func(call func(string, object) object) {
				search := object{"query": tc.term, "month": tc.month, "language": tc.lang}
				plan := object{"question": tc.term, "month": tc.month, "language": tc.lang}
				if tc.date != "" {
					if call("plan_query", plan)["status"] != "blocked" {
						t.Fatal("one day selected for a whole month")
					}
					plan["date"] = tc.date
				}
				if tc.tool == "read_traffic" {
					blocked := call("plan_query", plan)
					if blocked["status"] != "blocked" || blocked["mobility_arguments"] != nil {
						t.Fatal(blocked)
					}
					search["road_clock"] = "Europe/Madrid"
					plan["road_clock"] = "Europe/Madrid"
				}
				v := call("search_datasets", search)
				if v["total"] != 1.0 {
					t.Fatal(v)
				}
				ed := v["matches"].([]any)[0].(object)["editions"].([]any)
				if len(ed) != 1 {
					t.Fatal(ed)
				}
				a := ed[0].(object)["access"].(object)
				if a["tool"] != tc.tool || a["requires"] != nil {
					t.Fatal(a)
				}
				p := call("plan_query", plan)
				if p["status"] != "ready" || p["tool"] != tc.tool {
					t.Fatal(p)
				}
				args := p["mobility_arguments"].(object)
				for k, value := range a["arguments"].(object) {
					if args[k] != value {
						t.Fatal(k, value, args)
					}
				}
				page := call(tc.tool, args)
				if page["evidence_id"] == nil {
					t.Fatal("missing locator")
				}
				d := call("doctor", object{"namespace": a["namespace"], "month": tc.month, "road_clock": "Europe/Madrid", "verify": true})
				if tc.tool == "read_traffic" {
					empty := call("doctor", object{"namespace": "traffic", "month": "2001-02", "verify": true})
					if empty["status"] != "empty" {
						t.Fatal("reference-only month reported coverage", empty)
					}
				}
				if d["status"] != "verified" {
					t.Fatal(d)
				}
				disabled := cli(t, bin, store, plan, "-profile", "core", "plan_query")
				if disabled["status"] != "blocked" || disabled["mobility_arguments"] != nil {
					t.Fatal(disabled)
				}
			})
		})
	}
}
