package places

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/equipment"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func realReferences(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("CIVIC_PLACE_FILES")
	if dir == "" {
		t.Skip("set CIVIC_PLACE_FILES to the three municipal CSV files and pins.json")
	}
	root := t.TempDir()
	for file := range editions {
		a, _ := Adapter(file)
		s, err := snapshot.Import(root, filepath.Join(dir, "pins.json"), filepath.Join(dir, file), "", a)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		t.Log(file, s.ID, s.Source.Counts.Rows, s.Source.Excluded)
	}
	return root
}

func TestMunicipalReferences(t *testing.T) {
	root := realReferences(t)
	for _, tc := range []struct{ q, kind string }{
		{"Passeig de Gràcia 43", "address"}, {"43 Passeig de Gracia", "address"}, {"Paseo de Gracia, 43, Barcelona", "address"},
		{"Passeig de Gràcia", "street"}, {"Sagrada Família", "landmark"}, {"Plaza de Cataluña", "landmark"}, {"Casa Batlló", "landmark"}, {"Парк Гуэль", "landmark"},
		{"Passeig de Gràcia 99999", ""},
	} {
		r, err := Resolve(root, Request{Query: tc.q})
		if err != nil {
			t.Fatal(err)
		}
		t.Log(tc.q, r.Status, r.Total, r.Candidates)
		if tc.kind == "" {
			if r.Status != "not_found" {
				t.Errorf("%s unexpectedly matched", tc.q)
			}
		} else if r.Status != "resolved" || r.Candidates[0].Kind != tc.kind || r.Candidates[0].Lat < 41 || r.Candidates[0].Lon < 2 {
			t.Errorf("%s expected %s", tc.q, tc.kind)
		}
	}
	ties, err := Resolve(root, Request{Query: "Gràcia 43", Limit: 1})
	if err != nil || ties.Status != "ambiguous" || ties.Total < 2 || len(ties.Candidates) != 1 {
		t.Fatalf("expected ambiguity across street codes, got %+v %v", ties, err)
	}
	t.Log("Gràcia 43", ties.Status, ties.Total)
	refs, err := referenceSet(root, Request{})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{AddressesID, LandmarksID} {
		ref := refs.native[id]
		page, err := GeoJSON(root, MapRequest{SnapshotID: ref.ID, Limit: 3})
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != ref.Source.Counts.Rows || len(page.Features) != 3 || page.Next == "" || page.Total != page.Matched+page.Unlocated {
			t.Errorf("%s invalid counts", id)
		}
		t.Log(page.Kind, page.Matched, page.Unlocated)
	}
}

func TestInstalledBarcelonaMaps(t *testing.T) {
	root := os.Getenv("CIVIC_PLACE_STORE")
	if root == "" {
		t.Skip("set CIVIC_PLACE_STORE to an installed Barcelona store with district, location and spatial table snapshots")
	}
	entries, err := snapshot.List(root)
	if err != nil {
		t.Fatal(err)
	}
	area, err := Resolve(root, Request{Query: "district Eixample"})
	if err != nil || area.Status != "resolved" || area.Candidates[0].District != "02" {
		t.Fatalf("district Eixample: %v %v", area, err)
	}
	district := area.Candidates[0]
	kinds := map[string]bool{}
	for _, s := range entries {
		m := s.Source
		q := MapRequest{SnapshotID: s.ID, Limit: 3}
		switch {
		case m.Transform == equipment.Version || m.Transform == bicing.LocationVersion:
			q.At = m.DeclaredMonth + "-15T12:00:00+02:00"
		case strings.HasPrefix(m.Parser, "native-"):
			switch m.Parser {
			case "native-stations/v1", "native-auditoriums/v1", "native-agenda/v1", "native-culture/v1", "native-gauge-sites/v1", "native-road-map/v1", "native-districts/v1":
			default:
				continue
			}
		default:
			continue
		}
		page, err := GeoJSON(root, q)
		if err != nil {
			t.Errorf("%s: %v", s.ID, err)
			continue
		}
		t.Log(m.Input.File, m.DeclaredMonth, page.Matched, page.Unlocated)
		if page.Total != page.Matched+page.Unlocated || page.Matched < 1 || len(page.Features) != min(page.Matched, q.Limit) {
			t.Errorf("bad counts for %s", s.ID)
			continue
		}
		kinds[page.Kind] = true
		if page.Matched > 3 {
			next := q
			next.Cursor = page.Next
			second, err := GeoJSON(root, next)
			if err != nil || next.Cursor == "" || second.Matched != page.Matched || len(second.Features) == 0 || second.Features[0].ID == page.Features[0].ID {
				t.Errorf("bad cursor for %s: %v", s.ID, err)
			}
		}
		if page.Kind == "districts" || page.Kind == "positions" || page.Kind == "equipment" || page.Kind == "road-map" {
			q.District, q.DistrictSnapshotID = district.District, district.SnapshotID
			filtered, err := GeoJSON(root, q)
			if err != nil || filtered.Matched == 0 || filtered.Matched >= page.Matched {
				t.Errorf("district filter for %s: %v", s.ID, err)
			}
			t.Log("Eixample", filtered.Matched)
			q.District, q.DistrictSnapshotID = "", ""
			q.Lat, q.Lon, q.Radius = 41.39, 2.17, 1000
			circle, err := GeoJSON(root, q)
			if err != nil || circle.Matched == 0 || circle.Matched >= page.Matched {
				t.Errorf("circle for %s: %v", s.ID, err)
			}
			t.Log("1000 m", circle.Matched)
		}
	}
	for _, kind := range []string{"districts", "positions", "equipment", "road-map"} {
		if !kinds[kind] {
			t.Errorf("missing %s", kind)
		}
	}
}

// These checks refer to the reviewed school and station releases. A station
// can remain in the point directory after it has ceased reporting.
func TestCataloniaPlaceReferences(t *testing.T) {
	root := os.Getenv("CIVIC_CATALONIA_STORE")
	if root == "" {
		t.Skip("set CIVIC_CATALONIA_STORE to the reviewed Catalonia store")
	}
	for _, edition := range []string{"2024", "2026"} {
		schools, err := Resolve(root, Request{City: "Badalona", Query: "Cultural", Year: edition})
		if err != nil || schools.Status != "ambiguous" || schools.Total != 2 || len(schools.Candidates) != 2 {
			t.Fatal(schools, err)
		}
		for i, code := range []string{"08000864", "08000918"} {
			c := schools.Candidates[i]
			if c.ID != code || c.Name != "Cultural" || c.Edition != edition {
				t.Fatal(c)
			}
			m, err := GeoJSON(root, MapRequest{SnapshotID: c.SnapshotID, Lat: c.Lat, Lon: c.Lon, Radius: 10, Limit: 100})
			if err != nil || m.City != "badalona" || m.Edition != edition {
				t.Fatal(m, err)
			}
			found := false
			for _, f := range m.Features {
				if f.Properties.Key == code {
					found = true
				}
				if f.Properties.Key == schools.Candidates[1-i].ID {
					t.Fatal("wrong school inside radius", f.Properties)
				}
			}
			if !found {
				t.Fatalf("expected %s in its own 10 metre circle", code)
			}
			t.Log(edition, c.Name, code, c.Lat, c.Lon)
		}
	}
	_, err := Resolve(root, Request{City: "badalona", Query: "Cultural"})
	if err == nil || !strings.Contains(err.Error(), "ambiguous_edition") {
		t.Fatal("expected edition choice", err)
	}
	for label, code := range map[string]string{"Girona": "XJ", "Girona - Bombers": "DM"} {
		r, err := Resolve(root, Request{City: "Girona", Query: label})
		if err != nil || r.Status != "resolved" || r.Candidates[0].ID != code || r.City != "girona" {
			t.Fatal(r, err)
		}
		c := r.Candidates[0]
		m, err := GeoJSON(root, MapRequest{SnapshotID: c.SnapshotID, Lat: c.Lat, Lon: c.Lon, Radius: 500})
		if err != nil || m.Matched != 1 || m.Features[0].Properties.Key != code {
			t.Fatal(m, err)
		}
		t.Log(c.Name, code, c.Lat, c.Lon)
	}
}
