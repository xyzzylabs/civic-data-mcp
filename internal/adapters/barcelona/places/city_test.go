package places

import (
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func installPoints(t *testing.T, root, city, table, rows string) string {
	t.Helper()
	p := &snapshot.Profile{City: city, Title: "Named points", Columns: []string{"name", "lat", "lon"}, Label: "name", Latitude: "lat", Longitude: "lon"}
	a := tabular.PackAdapter("pack:"+city+":"+table, "Example", p)
	return install(t, root, table+".csv", []byte("name,lat,lon\n"+rows), a, "")
}

func TestPlaceCityScope(t *testing.T) {
	root := t.TempDir()
	girona := installPoints(t, root, "girona", "stations", "Centre,41.98,2.81\nTorre 01,41.99,2.82\n")
	lleida := installPoints(t, root, "lleida", "stations", "Centre,41.62,0.64\n")
	mataro := installPoints(t, root, "mataro", "other", "Estació,41.54,2.44\n")
	fields := make([]string, 32)
	fields[0], fields[1], fields[14], fields[29], fields[30] = "91", "Centre", "02", "41.39", "2.15"
	bcn := municipal(t, root, "opendatabcn_pics-csv.csv", strings.Join(fields, ",")+"\n")

	for _, tc := range []struct {
		q                Request
		wantCity, wantID string
	}{
		{Request{Query: "Centre"}, "barcelona", bcn},
		{Request{Query: "Centre", City: "Barcelona"}, "barcelona", bcn},
		{Request{Query: "Centre", City: "girona"}, "girona", girona},
		{Request{Query: "Torre 01", City: "Girona"}, "girona", girona},
		{Request{Query: "Centre", City: "Lleida"}, "lleida", lleida},
		{Request{Query: "Estacio", City: "Mataró"}, "mataro", mataro},
		{Request{Query: "Centre", SnapshotIDs: []string{lleida}}, "lleida", lleida},
	} {
		got, err := Resolve(root, tc.q)
		if err != nil || got.City != tc.wantCity || got.Status != "resolved" || len(got.Candidates) != 1 || got.Candidates[0].SnapshotID != tc.wantID || !slices.Equal(got.SnapshotIDs, []string{tc.wantID}) {
			t.Fatalf("%+v: %+v %v", tc.q, got, err)
		}
		if got.City != "barcelona" && len(got.Missing) != 0 {
			t.Errorf("wrong missing references: %+v", got.Missing)
		}
	}

	// An uninstalled city never falls back to a known name elsewhere.
	missing, err := Resolve(root, Request{City: "unavailable", Query: "Centre"})
	if err != nil || missing.City != "unavailable" || missing.Status != "not_found" || len(missing.Missing) != 0 || len(missing.SnapshotIDs) != 0 {
		t.Fatal(missing, err)
	}
	for _, q := range []Request{
		{Query: "Centre", City: "  .-- "},
		{Query: "Centre", City: "girona", SnapshotIDs: []string{bcn}},
		{Query: "Centre", City: "girona", SnapshotIDs: []string{lleida}},
		{Query: "Centre", SnapshotIDs: []string{girona, lleida}},
		{Query: "Centre", SnapshotIDs: []string{girona, bcn}},
	} {
		if _, err := Resolve(root, q); err == nil || !strings.Contains(err.Error(), "invalid_request") {
			t.Fatalf("accepted conflicting city or pin: %+v %v", q, err)
		}
	}
}

func TestPlaceCityAmbiguityAndEditions(t *testing.T) {
	root := t.TempDir()
	first := installPoints(t, root, "girona", "stations", "Centre,41.98,2.81\n")
	other := installPoints(t, root, "girona", "schools", "Centre,41.99,2.82\n")
	installPoints(t, root, "lleida", "stations", "Centre,41.62,0.64\n")
	q := Request{Query: "Centre", City: "girona", Limit: 1}
	got, err := Resolve(root, q)
	if err != nil || got.Total != 2 || len(got.Candidates) != 1 || got.Status != "ambiguous" || !slices.Contains(got.SnapshotIDs, first) || !slices.Contains(got.SnapshotIDs, other) {
		t.Fatal(got, err)
	}
	revised := installPoints(t, root, "girona", "stations", "Centre,41.97,2.80\n")
	if _, err := Resolve(root, q); err == nil || !strings.Contains(err.Error(), "ambiguous_edition") {
		t.Fatal("silently selected a revision", err)
	}
	for id, lat := range map[string]float64{first: 41.98, revised: 41.97} {
		q.SnapshotIDs = []string{id}
		got, err = Resolve(root, q)
		if err != nil || got.Status != "resolved" || got.Candidates[0].Lat != lat || got.Candidates[0].SnapshotID != id {
			t.Fatal(got, err)
		}
	}
	// The conflicting Girona revisions do not affect Lleida.
	got, err = Resolve(root, Request{City: "lleida", Query: "Centre"})
	if err != nil || got.Status != "resolved" || got.Candidates[0].Lat != 41.62 {
		t.Fatal(got, err)
	}
}

func TestMapCityScope(t *testing.T) {
	root := t.TempDir()
	a := installPoints(t, root, "girona", "stations", "Centre,41.98,2.81\nNear,41.9805,2.81\nFar,41.99,2.81\nMissing,,\n")
	b := installPoints(t, root, "lleida", "stations", "Centre,41.62,0.64\n")
	q := MapRequest{SnapshotID: a, Lat: 41.98, Lon: 2.81, Radius: 100, Limit: 1}
	p, err := GeoJSON(root, q)
	if err != nil || p.City != "girona" || p.Total != 4 || p.Matched != 2 || p.Unlocated != 1 || p.Next == "" || p.Features[0].Geometry.Coordinates != [2]float64{2.81, 41.98} {
		t.Fatal(p, err)
	}
	q.Cursor = p.Next
	p, err = GeoJSON(root, q)
	if err != nil || p.Next != "" || p.Features[0].Properties.Name != "Near" {
		t.Fatal(p, err)
	}
	q.SnapshotID = b
	if _, err = GeoJSON(root, q); err == nil {
		t.Fatal("cross-city cursor reuse")
	}
	q.Cursor = ""
	if p, err = GeoJSON(root, q); err != nil || p.City != "lleida" || p.Matched != 0 {
		t.Fatal(p, err)
	}
	district, _ := tabular.Adapter("BarcelonaCiutat_Districtes.json")
	const poly = `[{"Codi_Districte":"03","nom_districte":"Sants-Montjuïc","geometria_etrs89":"POLYGON ((10 0,20 0,30 10,10 10,10 0))","geometria_wgs84":"POLYGON ((2.1 41.3,2.2 41.3,2.2 41.4,2.1 41.4,2.1 41.3))"}]`
	d := install(t, root, "BarcelonaCiutat_Districtes.json", []byte(poly), district, "")
	q = MapRequest{SnapshotID: a, District: "03", DistrictSnapshotID: d}
	if _, err = GeoJSON(root, q); err == nil || !strings.Contains(err.Error(), "invalid_request") {
		t.Fatalf("accepted a Barcelona district for Girona: %v", err)
	}
	q.SnapshotID = installPoints(t, root, "barcelona", "stations", "Centre,41.35,2.15\n")
	if p, err = GeoJSON(root, q); err != nil || p.City != "barcelona" || p.Matched != 1 {
		t.Fatal(p, err)
	}
}

func TestNamedEditionFilter(t *testing.T) {
	root := t.TempDir()
	add := func(edition, rows string) string {
		t.Helper()
		p := &snapshot.Profile{City: "girona", Edition: edition, Title: "Schools", Columns: []string{"code", "name", "lat", "lon"}, KeyColumns: []string{"code"}, Latitude: "lat", Longitude: "lon", Label: "name"}
		return install(t, root, "schools-"+edition+".csv", []byte("code,name,lat,lon\n"+rows), tabular.PackAdapter("pack:girona:schools", "Directory", p), "")
	}
	old := add("2024", "001,Escola única,41.98,2.81\n002,Escola antiga,41.98,2.82\n")
	newID := add("2026", "001,Escola única,41.99,2.81\n003,Escola nova,41.98,2.80\n")
	stations := installPoints(t, root, "girona", "stations", "Centre,41.96,2.80\nEscola,41.97,2.80\n")
	for _, label := range []string{"Centre", "Escola"} {
		got, err := Resolve(root, Request{City: "girona", Query: label})
		if err != nil || got.Status != "resolved" || got.Candidates[0].SnapshotID != stations {
			t.Fatalf("unrelated editions blocked %s: %+v %v", label, got, err)
		}
	}
	for _, label := range []string{"Escola única", "Escola antiga", "Escola nova"} {
		_, err := Resolve(root, Request{City: "girona", Query: label})
		if err == nil || !strings.Contains(err.Error(), "ambiguous_edition") {
			t.Fatalf("silently chose an edition for %s: %v", label, err)
		}
	}
	q := Request{Query: "Escola unica", City: "girona", Year: "2024"}
	result, err := Resolve(root, q)
	if err != nil || result.Status != "resolved" || result.Year != "2024" || !slices.Equal(result.SnapshotIDs, []string{old}) {
		t.Fatal(result, err)
	}
	c := result.Candidates[0]
	if c.Edition != "2024" || c.ID != "001" || c.Lat != 41.98 {
		t.Fatal(c)
	}
	m, err := GeoJSON(root, MapRequest{SnapshotID: newID})
	if err != nil || m.Edition != "2026" || m.Matched != 2 || m.Features[0].Properties.Key != "001" {
		t.Fatal(m, err)
	}
	q.SnapshotIDs = []string{newID}
	if _, err = Resolve(root, q); err == nil {
		t.Fatal("mismatched year and snapshot accepted")
	}
	q.SnapshotIDs = nil
	q.Year = "2024/25"
	if _, err = Resolve(root, q); err == nil {
		t.Fatal("accepted a non-year")
	}
	q.Year = "2025"
	got, err := Resolve(root, q)
	if err != nil || got.Status != "not_found" || len(got.SnapshotIDs) != 0 {
		t.Fatal(got, err)
	}
	add("2026", "001,Escola única,41.92,2.81\n")
	q.Year = "2026"
	if _, err = Resolve(root, q); err == nil || !strings.Contains(err.Error(), "ambiguous_edition") {
		t.Fatal("silently chose a revision", err)
	}
	q.SnapshotIDs = []string{newID}
	got, err = Resolve(root, q)
	if err != nil || got.Status != "resolved" || got.Candidates[0].Lat != 41.99 {
		t.Fatal(got, err)
	}
}
