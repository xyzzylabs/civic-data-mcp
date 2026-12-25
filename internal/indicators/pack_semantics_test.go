package indicators

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/directory"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

func semanticPacks(t *testing.T) []regions.Pack {
	t.Helper()
	cities, err := filepath.Glob("../packs/catalonia/*.json")
	if err != nil {
		t.Fatal(err)
	}
	var files [][]byte
	for _, path := range append([]string{"../packs/barcelona.json"}, cities...) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, raw)
	}
	packs, err := regions.DecodeAll(files)
	if err != nil {
		t.Fatal(err)
	}
	return packs
}

func TestAllPackReleasesDescribed(t *testing.T) {
	described := map[string][]Measure{}
	var fields, listings, contracts int
	for _, p := range semanticPacks(t) {
		seen := map[string]bool{}
		for _, s := range p.Sources {
			seen[s.DatasetID] = true
			measures := packSemantics(p, s)
			if len(measures) == 0 {
				t.Fatalf("no annotation for %s", s.Key)
			}
			described[s.Key] = measures
			fields += len(measures)
			contracts += len(nativeDefinitions(p, s))
			ids := map[string]bool{}
			for _, m := range measures {
				if ids[m.ID] || m.ID == "" || m.Field == "" || m.Label == "" || m.Role == "" || m.Quality == "" ||
					m.Grain == "" || m.Method == "" || m.Universe == "" || !slices.Contains([]string{"adapter", "profile"}, m.Basis) {
					t.Errorf("%s missing or duplicate annotation %+v", s.Key, m)
				}
				ids[m.ID] = true
				if strings.HasPrefix(m.ID, "profile_") {
					t.Errorf("%s fell back to generic annotations", s.Key)
				}
				if (strings.HasPrefix(s.Key, "socrata-") || strings.HasPrefix(s.Key, "ckan-")) && m.Role == "measurement" {
					t.Errorf("%s is metadata, got %+v", s.Key, m)
				}
			}
		}
		for _, d := range p.Catalog {
			if seen[d.ID] {
				continue
			}
			listings++
			ms := packSemantics(p, regions.Source{DatasetID: d.ID})
			if d.ID != catalog.FlowsID || len(ms) != 2 || ms[0].Basis != "metadata" || ms[0].Field != "viajes" || ms[1].Field != "viajes_km" {
				t.Fatal(d.ID, ms)
			}
		}
	}
	t.Logf("%d releases, %d annotations, %d contracts, %d catalog-only entries", len(described), fields, contracts, listings)
	if len(described) != 139 || contracts != 86 || listings != 1 {
		t.Fatal("review new releases and update semantic coverage")
	}
	for _, c := range []struct{ key, id, role, unit string }{
		{"traffic-2024-04", "traffic_state", "category", ""},
		{"travel-2024-04", "current_travel_time", "measurement", "s"},
		{"noise-2025-04", "laeq_hour", "measurement", "dB"},
		{"gauge-values-2024", "gauge_imd", "measurement", ""},
		{"bicing-status-2025-04", "bikes_available", "measurement", "count"},
		{"bicing-info-2024-04", "bike_station_location", "geometry", "degree"},
		{"city-air-2024-04", "air_slot_flag", "category", ""},
		{"air-summary-2024-04", "air_report_count", "measurement", "count"},
		{"girona-air-2025-04", "air_pollutant_slot", "measurement", ""},
		{"girona-xema-stations", "weather_station_id", "identifier", ""},
		{"barcelona-power-2025-04", "precipitation_mm", "measurement", "mm"},
		{"meteo-daily-2025-04", "daily_ppt", "measurement", ""},
	} {
		if !slices.ContainsFunc(described[c.key], func(m Measure) bool {
			return m.ID == c.id && m.Role == c.role && m.Unit == c.unit
		}) {
			t.Errorf("%s missing %+v", c.key, c)
		}
	}
}

func TestPackSemanticsRequireSourceEvidence(t *testing.T) {
	for _, p := range semanticPacks(t) {
		switch p.City {
		case "barcelona":
			s, _ := p.Find("traffic-2024-04")
			s.Input.URL = "https://data.example.org/traffic"
			if len(packSemantics(p, s)) != 0 {
				t.Fatal("foreign URL accepted for native edition")
			}
			s, _ = p.Find("noise-2024-04")
			s.Energy = false
			if ms := packSemantics(p, s); len(ms) != 1 || ms[0].Grain != "minute" {
				t.Fatal("presence-only snapshot cannot expose derived hourly levels", ms)
			}
			s.Month = "bad"
			if len(packSemantics(p, s)) != 0 {
				t.Fatal("malformed month")
			}
			for i := range p.Catalog {
				if p.Catalog[i].ID == catalog.FlowsID {
					p.Catalog[i].URL = "https://data.example.org/trips"
				}
			}
			rows := packSemantics(p, regions.Source{DatasetID: catalog.FlowsID})
			if len(rows) != 1 || rows[0].Role != "record" {
				t.Fatal("foreign listing treated as a native source", rows)
			}
		case "girona":
			for _, key := range []string{"girona-air-2025-04", "girona-xema-stations", "girona-schools-2024"} {
				s, _ := p.Find(key)
				s.Input.URL = strings.Replace(s.Input.URL, "analisi.transparenciacatalunya.cat", "foreign.example.org", 1)
				rows := packSemantics(p, s)
				if len(rows) == 0 {
					t.Fatal("lost structural information", key)
				}
				for _, m := range rows {
					if !strings.HasPrefix(m.ID, "profile_") || m.Role == "measurement" || m.Basis != "profile" {
						t.Fatalf("inferred specific semantics from an unrelated URL on %s: %+v", key, m)
					}
				}
			}
			s, _ := p.Find("girona-air-2025-04")
			s.Input.URL += "&%24select=wrong"
			if ms := packSemantics(p, s); len(ms) == 0 || !strings.HasPrefix(ms[0].ID, "profile_") {
				t.Fatal("ambiguous selection", ms)
			}
			if airColumns(s.Profile.Columns[:len(s.Profile.Columns)-1]) {
				t.Fatal("partial slot projection")
			}
		}
	}
}

// Compare each rule to the manifest bound to the exact source pin. This
// checks column identity, independently of any numeric interpretation.
func TestPackSemanticFieldsAgainstManifests(t *testing.T) {
	root := os.Getenv("CIVIC_DOMAIN_STORE")
	if root == "" {
		t.Skip("requires saved Catalan engineering releases")
	}
	all, err := snapshot.List(root)
	if err != nil {
		t.Fatal(err)
	}
	var checked, releases int
	for _, p := range semanticPacks(t) {
		for _, s := range p.Sources {
			var columns []string
			for _, snap := range directory.Versions(all, s) {
				if snap.Source.Input.SHA256 == s.Input.SHA256 {
					columns = strings.Split(snap.Source.Columns, ",")
					if !slices.Equal(nativeMeasures(snap.Source), packSemantics(p, s)) {
						t.Errorf("manifest and pack semantics differ for %s", s.Key)
					}
					break
				}
			}
			if len(columns) == 0 {
				t.Fatalf("no matching manifest for %s", s.Key)
			}
			releases++
			for _, m := range packSemantics(p, s) {
				fields := strings.Split(m.Field, ",")
				switch m.Field {
				case "codi_variable=32", "codi_variable=35":
					fields = []string{"codi_variable", "valor_lectura"}
				case "VALOR (ACRÒNIM=TM)", "VALOR (ACRÒNIM=PPT)":
					fields = []string{"VALOR", "ACRÒNIM"}
				case "H01–H24", "V01–V24", "h01–h24":
					fields = nil
					for i := 1; i <= 24; i++ {
						fields = append(fields, fmt.Sprintf("%c%02d", m.Field[0], i))
					}
				}
				for _, field := range fields {
					if !slices.Contains(columns, field) {
						t.Errorf("%s is missing %q (%s)", s.Key, field, m.ID)
					}
					checked++
				}
			}
		}
	}
	t.Logf("%d source field bindings across %d release manifests", checked, releases)
}
