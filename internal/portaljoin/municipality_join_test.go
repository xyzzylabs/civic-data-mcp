package portaljoin

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestMunicipalAssignment(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	id := territoryTable(t, root, westTerritory,
		`080023;East;"SRID=4326;POLYGON((2 41,3 41,3 42,2 42,2 41))"`)
	codes := installCSV(t, root, "codes", "ine6;year\n080018;2025\n080023;2024\n080019;2025\n080039;2025\nTOTAL;2025")
	points := installCSV(t, root, "points", "lat;lon;year\n41.5;1.5;2025\n41.5;1.5;2024\n41.5;2.5;2024\n41.5;2;2024\n41.3;1.3;2025")
	q := Request{Left: Input{TableID: codes.ID}, Right: Input{TableID: points.ID}, SameMunicipality: true, TerritoryTableIDs: []string{id}, Grain: "year"}
	got, err := Join(ctx, root, q)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalPairs != 2 || *got.MatchedBuckets != 2 || got.Left.Municipality == nil || got.Right.Space == nil ||
		got.Matches[0].TerritoryCode != "080018" || got.Matches[0].MunicipalityCode != "08001" || got.Matches[0].Bucket != "2025" ||
		got.Matches[1].TerritoryCode != "080023" || got.Matches[1].Bucket != "2024" || got.Matches[1].RightOffset != 2 ||
		!maps.Equal(got.Left.Excluded, map[string]int{"municipality_not_in_index": 2, "invalid_municipality": 1}) ||
		!maps.Equal(got.Right.Excluded, map[string]int{"boundary_or_crossing": 1, "outside_territories": 1}) {
		t.Fatal(got)
	}
	if again, err := Join(ctx, root, got.Request); err != nil || again.ResultSHA256 != got.ResultSHA256 {
		t.Fatal("unstable municipal assignment", err)
	}
	idx, err := LoadTerritories(ctx, root, q.TerritoryTableIDs)
	if err != nil {
		t.Fatal(err)
	}
	if cached, err := idx.Join(ctx, root, q); err != nil || cached.ResultSHA256 != got.ResultSHA256 {
		t.Fatal("reused boundary index changed the result", err)
	}
	for _, ids := range [][]string{nil, {"different"}} {
		stale := q
		stale.TerritoryTableIDs = ids
		if _, err := idx.Join(ctx, root, stale); err == nil {
			t.Fatal("reused an unbound index")
		}
	}
	// Five digits are sufficient only if the corresponding municipality is in the index.
	q.Grain = ""
	q.Left = Input{TableID: installCSV(t, root, "areas", `shape;label
"SRID=4326;POLYGON((1.5 41.5,1.7 41.5,1.7 41.7,1.5 41.7,1.5 41.5))";west
"SRID=4326;POLYGON((1.5 41.5,2.1 41.5,2.1 41.7,1.5 41.7,1.5 41.5))";crossing`).ID}
	q.Right = Input{TableID: installCSV(t, root, "ine", "ine5;label\n08001;west\n08003;absent").ID}
	got, err = Join(ctx, root, q)
	if err != nil || got.TotalPairs != 1 || got.Matches[0].TerritoryCode != "080018" || got.Left.Excluded["boundary_or_crossing"] != 1 || got.Right.Excluded["municipality_not_in_index"] != 1 {
		t.Fatal(got, err)
	}
}

func TestMunicipalSourceChoice(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	id := territoryTable(t, root, westTerritory)
	index, err := LoadTerritories(ctx, root, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	q := Request{SameMunicipality: true, TerritoryTableIDs: []string{id}}
	w, err := q.validate()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.useTerritories(q, index); err != nil {
		t.Fatal(err)
	}
	left := sample(Row{"MUN": "080018", "value": 2}, Row{"MUN": "TOTAL", "value": 3}, Row{"MUN": "08001", "value": 1}, Row{"MUN": "999999", "value": 5})
	left.scope.Portal = "idescat"
	left.scope.DatasetID = "test/1/1/mun"
	right := sample(Row{"ine6": "080018", "lat": 41.5, "lon": 1.5}, Row{"ine6": "080019", "lat": 41.5, "lon": 1.6}, Row{"ine6": nil, "lat": 41.5, "lon": 1.7})
	got, err := joinTables(ctx, left, right, q, w)
	if err != nil || got.TotalPairs != 1 || got.Left.Excluded["invalid_municipality"] != 3 ||
		got.Right.Excluded["municipality_not_in_index"] != 1 || got.Right.Excluded["missing_municipality"] != 1 || got.Right.Space != nil {
		t.Fatal(got, err)
	}
	q.Right.SpaceFields = []string{"lat", "lon"}
	got, err = joinTables(ctx, left, right, q, w)
	if err != nil || got.TotalPairs != 3 || got.Right.Municipality != nil || got.Right.Space == nil {
		t.Fatal(got, err)
	}
	left.scope.DatasetID = "test/1/1/com"
	left.fields = append(left.fields, Field{Name: "INE"})
	left.rows[0]["INE"] = "08001"
	if got := municipalityAxis(left); got.Status != "unavailable" {
		t.Fatal("county dimensions mistaken for municipalities", got)
	}
	if _, err = joinTables(ctx, left, right, q, w); err == nil {
		t.Fatal("accepted a non-municipal table")
	}
	q.Right.MunicipalityField = "ine6"
	if _, err = q.validate(); err == nil {
		t.Fatal("accepted conflicting geography fields")
	}
	q.Right = Input{CRS: spaceGeographic}
	if _, err = q.validate(); err == nil {
		t.Fatal("accepted a CRS without explicit fields")
	}
	q.Right = Input{}
	q.PairRadiusM = 20
	if _, err = q.validate(); err == nil {
		t.Fatal("accepted a radius without a fixed territory")
	}
	q.PairRadiusM = 0
	q.TerritoryTableIDs = make([]string, 17)
	if _, err = q.validate(); err == nil {
		t.Fatal("accepted too many tables")
	}
}

// Compare the publisher's municipality code and polygon assignment for
// the same Idescat rows against a complete set of municipal centres.
func TestIdescatMunicipalityReal(t *testing.T) {
	dir := os.Getenv("CIVIC_IDESCAT_CAPTURE")
	if dir == "" {
		t.Skip("set CIVIC_IDESCAT_CAPTURE to the saved Idescat PMH audit")
	}
	store, src := territoryAudit(t)
	ctx := t.Context()
	raw, err := os.ReadFile(filepath.Join(dir, "tarragona-lookup.json"))
	if err != nil {
		t.Fatal(err)
	}
	var lookup struct {
		ID string `json:"capture_id"`
	}
	if err := json.Unmarshal(raw, &lookup); err != nil {
		t.Fatal(err)
	}
	q := Request{Left: Input{CaptureIDs: []string{lookup.ID}, Columns: []string{"MUN", "YEAR", "value"}}, Right: src.Left, SameMunicipality: true, TerritoryTableIDs: src.Right.TableIDs}
	q.Right.SpaceFields = []string{"latitud", "longitud"}
	w, err := q.validate()
	if err != nil {
		t.Fatal(err)
	}
	index, err := LoadTerritories(ctx, store, q.TerritoryTableIDs)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.useTerritories(q, index); err != nil {
		t.Fatal(err)
	}
	budget := byteLimit
	l, err := loadSide(ctx, filepath.Join(dir, "store"), q.Left, &budget)
	if err != nil {
		t.Fatal(err)
	}
	r, err := loadSide(ctx, store, q.Right, &budget)
	if err != nil {
		t.Fatal(err)
	}
	got, err := joinTables(ctx, l, r, q, w)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalPairs != 3 || got.Right.EligibleRows != 947 || got.Right.MatchedRows != 1 || got.Right.Space == nil || got.Left.Municipality == nil {
		t.Fatal(got)
	}
	for _, m := range got.Matches {
		if m.TerritoryCode != "431482" || m.LeftValues["MUN"] != m.TerritoryCode || m.RightValues["codi_municipi"] != m.TerritoryCode {
			t.Fatal(m)
		}
	}
	q.Right.SpaceFields = nil
	q.Right.MunicipalityField = "codi_municipi"
	direct, err := joinTables(ctx, l, r, q, w)
	if err != nil || direct.TotalPairs != got.TotalPairs || direct.Matches[0].RightOffset != got.Matches[0].RightOffset || direct.Right.Space != nil {
		t.Fatal(direct, err)
	}
	t.Logf("Idescat PMH rows %d, centres %d, matched codes %d", got.Left.EligibleRows, got.Right.EligibleRows, got.Right.MatchedRows)
}
