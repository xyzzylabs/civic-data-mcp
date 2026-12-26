package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
)

func profileTool(t *testing.T, tools []Tool, name string) Tool {
	t.Helper()
	n := slices.IndexFunc(tools, func(tool Tool) bool { return tool.Name == name })
	if n < 0 {
		t.Fatal(name)
	}
	return tools[n]
}

func TestProfilesAndFingerprints(t *testing.T) {
	if _, err := Profile("", false, "", "anything"); err == nil {
		t.Fatal("unrecognized profile accepted")
	}
	for _, online := range []bool{false, true} {
		seen := map[string]bool{}
		for _, profile := range []string{"core", "geo", "research", "transport", "all"} {
			tools, err := Profile("", online, "", profile)
			if err != nil {
				t.Fatal(err)
			}
			doc := profileTool(t, tools, "doctor")
			v, err := doc.Run(t.TempDir(), []byte("{}"))
			if err != nil {
				t.Fatal(err)
			}
			report := v.(Report)
			info := report.Configuration
			b, _ := json.Marshal(tools)
			if info.Profile != profile || info.Online != online || len(info.Tools) != len(tools) || info.SchemaSHA256 != snapshot.Hash(b) || !snapshot.DigestPattern.MatchString(info.RegistrySHA256) || report.Status != "empty" {
				t.Fatal(report)
			}
			for _, name := range info.Tools {
				if profile == "all" && !seen[name] {
					t.Errorf("unassigned tool %s", name)
				}
				seen[name] = true
			}
			for _, name := range []string{"list_archive_permissions", "check_archive_permission", "find_source_alternatives", "find_missing_sources", "read_source_package", "list_archives", "search_archive", "search_history", "search_timeline", "search_newspapers", "lookup_street_names", "inspect_sample"} {
				profileTool(t, tools, name)
			}
			if slices.Contains(info.Tools, "search_source_alternatives") != online || slices.Contains(info.Tools, "search_missing_sources") != online || slices.Contains(info.Tools, "build_source_package") != online || slices.Contains(info.Tools, "search_ahcb") != online || slices.Contains(info.Tools, "search_uab_press") != online || slices.Contains(info.Tools, "capture_newspaper") != online || slices.Contains(info.Tools, "capture_archive") != online {
				t.Fatal("unexpected archive writer availability")
			}
			finder := profileTool(t, tools, "find_source")
			if !slices.Contains(info.Tools, finder.Name) || !slices.Equal(finder.Input.Required, []string{"question"}) {
				t.Fatalf("unexpected question-based discovery contract in profile %s", profile)
			}
			if slices.Contains(info.Tools, "acquire_source") != online {
				t.Fatalf("unexpected acquire_source availability in profile %s (online=%t)", profile, online)
			}
			if online {
				input := profileTool(t, tools, "acquire_source").Input
				if !slices.Equal(input.Required, []string{"question"}) || input.Properties["dry_run"] == nil || input.Properties["max_pages"] == nil || input.Properties["url"] != nil {
					t.Fatalf("unexpected acquisition contract in profile %s", profile)
				}
			}
			if !slices.Contains(info.Tools, "select_source") || !slices.Contains(info.Tools, "source_history") || slices.Contains(info.Tools, "read_traffic") != (profile == "all" || profile == "transport") || slices.Contains(info.Tools, "prepare_dataset") != online {
				t.Fatal(info)
			}
		}
	}
}

func TestAcquisitionRequiresBuiltInCatalog(t *testing.T) {
	tools, err := Profile("../../examples/packs/local-pack.json", true, "", "all")
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Name == "search_source_alternatives" || tool.Name == "search_missing_sources" || tool.Name == "build_source_package" || tool.Name == "acquire_source" || tool.Name == "capture_archive" || tool.Name == "capture_newspaper" || tool.Name == "search_ahcb" || tool.Name == "search_uab_press" {
			t.Fatal("custom pack exposed a built-in acquisition tool")
		}
	}
}

func TestDoctorTamperAndDependencies(t *testing.T) {
	root := t.TempDir()
	id := prepareRoad(t, root)
	doctor := profileTool(t, Tools, "doctor")
	inspect := func(s string) Report {
		t.Helper()
		out, err := doctor.Run(root, []byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return out.(Report)
	}
	if v := inspect(`{"verify":true}`); v.Status != "verified" || v.Total != 1 || v.Checks[0].ID != id {
		t.Fatal(v)
	}
	path := filepath.Join(root, id, "source.csv")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-2] ^= 1
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if v := inspect("{}"); v.Status != "inspected" {
		t.Fatal(v)
	}
	if v := inspect(`{"verify":true}`); v.Status != "attention" || v.Checks[0].Error != "digest_mismatch" {
		t.Fatal(v)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if v := inspect("{}"); v.Status != "attention" || v.Checks[0].Error != "missing_file" {
		t.Fatal(v)
	}
	prepareRoad(t, filepath.Join(root, "traffic"))
	v := inspect(`{"namespace":"traffic","month":"2024-04"}`)
	if v.Total != 1 || v.Status != "attention" || len(v.Checks[0].Access.Requires) != 3 || v.Checks[0].Status != "blocked" {
		t.Fatal(v)
	}
	if _, err = doctor.Run(root, []byte(`{"road_clock":"UTC"}`)); err == nil {
		t.Fatal("inferred clock")
	}
}

func TestMobilityPlannerRejectsLossySelection(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		q    PlanRequest
		code string
	}{
		{PlanRequest{Question: "MITMS", Date: "2024-04-31"}, "invalid_date"},
		{PlanRequest{Question: "MITMS 2024-04-01 2024-04-02"}, "conflicting_dates"},
		{PlanRequest{Question: "TRAMS 2024-04-01"}, "unsupported_date"},
		{PlanRequest{Question: "MITMS and noise 2024-04"}, "incompatible_sources"},
		{PlanRequest{Question: "поездки между районами в Барселоне 2024-04-01", Language: "ru"}, "missing_source"},
	} {
		expectPlanBlock(t, root, tc.q, tc.code)
	}
}

func TestLegacyPackDescription(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "readings.json")
	raw := []byte(`[{"code":"01","value":0,"observed":"2001-02-01"},{"code":"02","value":null,"observed":"2001-02-02"}]
`)
	if err := os.WriteFile(input, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := packs.Import(dir, "../../examples/packs/local-pack.json", "readings", input)
	if err != nil {
		t.Fatal(err)
	}
	d, err := DescribeDataset(dir, DatasetRequest{s.ID})
	if err != nil || !slices.Contains(d.Tools, "profile_portal") {
		t.Fatal(d, err)
	}
	d.Tools = slices.DeleteFunc(d.Tools, func(s string) bool { return s == "profile_portal" || s == "join_portals" })
	d.EvidenceID = ""
	b, _ := json.Marshal(d)
	id := "ds1." + s.ID + "." + snapshot.Hash(b)
	r, err := GetEvidence(dir, Lookup{id})
	if err != nil || r.EvidenceID != id || !slices.Equal(r.Description.Tools, d.Tools) {
		t.Fatal(r, err)
	}
}
