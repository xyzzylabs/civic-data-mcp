package places

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func install(t *testing.T, root, file string, data []byte, a snapshot.Adapter, month string) string {
	t.Helper()
	pin := snapshot.Pin{File: file, Synthetic: true, SHA256: snapshot.Hash(data)}
	doc, err := json.Marshal(map[string]any{"access_date": "2025-05-01", "inputs": []snapshot.Pin{pin}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for path, body := range map[string][]byte{"pins.json": doc, file: data} {
		if err = os.WriteFile(filepath.Join(dir, path), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := snapshot.Import(root, filepath.Join(dir, "pins.json"), filepath.Join(dir, file), month, a)
	if err != nil {
		t.Fatal(err)
	}
	return s.ID
}

func municipal(t *testing.T, root, file, data string) string {
	t.Helper()
	a, _ := Adapter(file)
	text := editions[file].header + "\n" + data
	raw := []byte(text)
	if editions[file].encoding == "UTF-16LE" {
		raw = []byte{0xff, 0xfe}
		for _, u := range utf16.Encode([]rune(text)) {
			raw = binary.LittleEndian.AppendUint16(raw, u)
		}
	}
	return install(t, root, file, raw, a, "")
}

func TestResolveAddresses(t *testing.T) {
	root := t.TempDir()
	names := municipal(t, root, "carrerer.csv", "001,01,C,Arc,Carrer de l'Arc,0001,0020\n002,02,Pg,Arc,Passeig de l'Arc,0001,0001\n")
	address := func(code, start, letter, end, x string) string {
		return strings.Join([]string{code, "Arc", start, letter, end, letter, "1", "01", "Center", "02", "Test", "1", "1", "1", "1", "1", "1", "1", "1", x, "41.39"}, ",") + "\n"
	}
	points := municipal(t, root, "llista_adreces_edificis.csv", address("001", "0001", "", "0005", "2.1")+address("001", "0003", "B", "0003", "2.2")+address("002", "0001", "", "0001", "2.1")+address("001", "0010", "", "0010", ""))
	for _, tc := range []struct {
		query, status, kind string
		count               int
	}{
		{"Calle de l'Arc 1", "resolved", "address", 1},
		{"C. de l’Arc 003B", "resolved", "address", 1},
		{"5 Carrer de l'Arc", "resolved", "address", 1},
		{"Carrer de l'Arc 3", "not_found", "", 0},  // no interpolation or dropped letter
		{"Carrer de l'Arc 10", "not_found", "", 0}, // missing longitude
		{"l'arc 1", "ambiguous", "address", 2},
		{"Carrer de l'Arc", "resolved", "street", 1},
		{"Carrer de l'Ar", "ambiguous", "street", 1},
	} {
		got, err := Resolve(root, Request{Query: tc.query, Limit: 1})
		if err != nil || got.Status != tc.status || got.Total != tc.count || !got.Synthetic || len(got.Candidates) != min(tc.count, 1) {
			t.Fatalf("%s: %+v %v", tc.query, got, err)
		}
		if tc.count > 0 {
			c := got.Candidates[0]
			if c.Kind != tc.kind || c.SnapshotID != points || c.StreetSnapshotID != names || c.Validity == "" || c.Accuracy == "" {
				t.Fatal(c)
			}
		}
	}
	q := Request{Query: "Carrer de l'Arc", SnapshotIDs: []string{points}}
	if got, err := Resolve(root, q); err != nil || got.Status != "not_found" || len(got.Missing) != 3 {
		t.Fatal(got, err)
	}
	if _, err := GeoJSON(root, MapRequest{SnapshotID: names}); err == nil {
		t.Fatal("street register has no point geometry")
	}
}

func TestLandmarkAliasesIntegrityAndSelection(t *testing.T) {
	root := t.TempDir()
	const file = "opendatabcn_pics-csv.csv"
	row := func(id, name string) string {
		fields := make([]string, 32)
		fields[0], fields[1], fields[14], fields[24], fields[29], fields[30] = "\ufeff"+id, name, "02", "private field", "41.39", "2.15"
		return strings.Join(fields, ",") + "\n"
	}
	id := municipal(t, root, file, row("91", "Casa Batlló")+row("92", "Casa X"))
	q := Request{Query: "дом бальо"}
	r, err := Resolve(root, q)
	if err != nil || r.Status != "resolved" || r.Candidates[0].ID != "91" {
		t.Fatal(r, err)
	}
	page, err := GeoJSON(root, MapRequest{SnapshotID: id})
	raw, _ := json.Marshal(page)
	if err != nil || strings.Contains(string(raw), "private field") || !strings.Contains(string(raw), "[2.15,41.39]") {
		t.Fatal(string(raw), err)
	}
	municipal(t, root, file, row("93", "Casa Batlló"))
	if _, err = Resolve(root, q); err == nil {
		t.Fatal("silently selected an edition")
	}
	q.SnapshotIDs = []string{id}
	if got, err := Resolve(root, q); err != nil || got.Status != "resolved" {
		t.Fatal(got, err)
	}
	path := filepath.Join(root, id, "source.csv")
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Resolve(root, q); err == nil || !strings.Contains(err.Error(), "digest_mismatch") {
		t.Fatal(err)
	}
	if _, err = GeoJSON(root, MapRequest{SnapshotID: id}); err == nil || !strings.Contains(err.Error(), "digest_mismatch") {
		t.Fatal(err)
	}
}

func TestProfilePagination(t *testing.T) {
	root := t.TempDir()
	p := &snapshot.Profile{City: "Example", Title: "Points", Columns: []string{"name", "x", "y"}, Longitude: "x", Latitude: "y", Label: "name"}
	id := install(t, root, "points.csv", []byte("name,x,y\nCafé,2.1,41.3\nCafé,2.2,41.4\nCafé,,\n"), tabular.PackAdapter("pack:Example:points", "Test", p), "")
	got, err := Resolve(root, Request{Query: "cafe", SnapshotIDs: []string{id}, Limit: 1})
	if err != nil || got.Total != 2 || got.Status != "ambiguous" || got.Candidates[0].ID != "1" {
		t.Fatal(got, err)
	}
	q := MapRequest{SnapshotID: id, Limit: 1}
	first, err := GeoJSON(root, q)
	if err != nil || first.Matched != 2 || first.Unlocated != 1 || first.Next == "" || first.Type != "FeatureCollection" {
		t.Fatal(first, err)
	}
	q.Cursor = first.Next
	last, err := GeoJSON(root, q)
	if err != nil || last.Next != "" || last.Matched != 2 || last.Features[0].ID == first.Features[0].ID {
		t.Fatal(last, err)
	}
	q.Limit++
	if _, err = GeoJSON(root, q); err == nil {
		t.Fatal("reused a cursor for a different query")
	}
	q.Cursor = ""
	q.Lat, q.Lon, q.Radius = 41.4, 2.2, 1
	nearby, err := GeoJSON(root, q)
	if err != nil || nearby.Matched != 1 || nearby.Features[0].Properties.Key != "2" {
		t.Fatal(nearby, err)
	}
	for _, invalid := range []MapRequest{
		{SnapshotID: id, Limit: 101}, {SnapshotID: id, Cursor: "garbage"}, {SnapshotID: id, At: "2025-04-15T12:00:00Z"},
		{SnapshotID: id, District: "02"}, {SnapshotID: id, District: "2", DistrictSnapshotID: id}, {SnapshotID: id, Lat: 41.3, Lon: 2.1},
		{SnapshotID: id, Lat: 91, Lon: 2.1, Radius: 10}, {SnapshotID: id, Lat: 41.3, Lon: 2.1, Radius: 10, District: "02"},
	} {
		if _, err := GeoJSON(root, invalid); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
}

func TestRoadCrossingAndDistrict(t *testing.T) {
	root := t.TempDir()
	const poly = `[{"Codi_Districte":"03","nom_districte":"Sants-Montjuïc","geometria_etrs89":"POLYGON ((10 0,20 0,30 10,10 10,10 0))","geometria_wgs84":"POLYGON ((2.1 41.3,2.2 41.3,2.2 41.4,2.1 41.4,2.1 41.3))"}]`
	add := func(file, data string) string {
		a, _ := tabular.Adapter(file)
		return install(t, root, file, []byte(data), a, "")
	}
	districts := add("BarcelonaCiutat_Districtes.json", poly)
	road := add("transit_relacio_trams.csv", "Tram,Descripció,Coordenades\n1,Across,\"2.05,41.35,2.25,41.35\"\n2,Bad,unknown\n")
	place, err := Resolve(root, Request{Query: "distrito de Sants Montjuic"})
	if err != nil || place.Status != "resolved" || place.Candidates[0].District != "03" || place.Candidates[0].Lat != 0 {
		t.Fatal(place, err)
	}
	for _, q := range []MapRequest{
		{SnapshotID: road, District: "03", DistrictSnapshotID: districts},
		{SnapshotID: road, Lat: 41.35, Lon: 2.15, Radius: 5},
	} {
		p, err := GeoJSON(root, q)
		if err != nil || p.Matched != 1 || p.Unlocated != 1 || p.Features[0].Geometry.Type != "LineString" {
			t.Fatal(p, err)
		}
	}
	district, err := GeoJSON(root, MapRequest{SnapshotID: districts, District: "03"})
	if err != nil || district.Matched != 1 || district.Features[0].Geometry.Type != "Polygon" {
		t.Fatal(district, err)
	}
}

func TestAsOfAvailability(t *testing.T) {
	root := t.TempDir()
	const date = "2025-04-15T12:00:00+02:00"
	at, _ := time.Parse(time.RFC3339, date)
	m := snapshot.Manifest{Transform: bicing.LocationVersion, Timezone: "Europe/Madrid", DeclaredMonth: "2025-04"}
	index, _ := json.Marshal(bicing.Locations{Ticks: []int64{at.Unix() - 900, at.Unix() + 60}, Stations: map[string][]bicing.Run{
		"1": {{First: 0, Last: 0, Lat: 41.3, Lon: 2.1}}, "2": {{First: 1, Last: 1, Lat: 41.4, Lon: 2.2}},
	}})
	for _, tc := range []struct{ offset, want int }{{0, 1}, {1, 0}, {60, 1}} {
		p := page{Collection: Collection{At: at.Add(time.Duration(tc.offset) * time.Second).Format(time.RFC3339)}, limit: 10}
		if err := p.timeline(m, index); err != nil || p.Matched != tc.want || p.Matched+p.Unlocated != 2 {
			t.Fatal(p, err)
		}
	}
	csv := equipment.Header + "\nA,01,C,Street,1,1,Quarter,1,District,41.39,2.15,2025-04-15,2025-04-16,Traffic\n"
	id := install(t, root, equipment.Filename, []byte(csv), equipment.Adapter, "2025-04")
	p, err := GeoJSON(root, MapRequest{SnapshotID: id, At: date})
	if err != nil || p.Matched != 1 || !p.Features[0].Properties.Boundary {
		t.Fatal(p, err)
	}
	for _, bad := range []string{"", "2025-04-01", "2025-04-01T10:00:00+26:00", "2025-05-01T00:00:00+02:00"} {
		if _, err := GeoJSON(root, MapRequest{SnapshotID: id, At: bad}); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestReferenceValidation(t *testing.T) {
	if _, ok := Adapter("places.csv"); ok {
		t.Fatal("unregistered adapter")
	}
	for file, e := range editions {
		a, ok := Adapter(file)
		if !ok || !a.WholeFile {
			t.Fatal(file)
		}
		if _, err := a.Describe(snapshot.Pin{File: file, URL: "https://example.org/not-the-registered-url"}, time.Time{}); err == nil {
			t.Fatal("accepted unregistered URL")
		}
		for _, bad := range []string{"", "other_header\n1\n", e.header + "\n", e.header + "\nshort,row\n"} {
			if _, err := e.scan([]byte(bad), nil); err == nil {
				t.Errorf("%s accepted an invalid reference", file)
			}
		}
	}
	root := t.TempDir()
	for _, q := range []Request{{}, {Query: "   "}, {Query: "Barcelona", Limit: 21}, {Query: "Test", SnapshotIDs: []string{"unknown"}}} {
		if _, err := Resolve(root, q); err == nil {
			t.Errorf("accepted %+v", q)
		}
	}
}
