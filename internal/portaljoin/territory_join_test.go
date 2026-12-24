package portaljoin

import (
	"maps"
	"testing"
)

func TestTerritoryJoin(t *testing.T) {
	root := t.TempDir()
	id := territoryTable(t, root, westTerritory,
		`080023;East;"SRID=4326;POLYGON((2 41,3 41,3 42,2 42,2 41))"`)
	left := installCSV(t, root, "left", "lat;lon\n41.3;1.3\n41.5;2\n41.5;2.5\n41.5;1.5\n41.5;3.5")
	right := installCSV(t, root, "right", `shape;label
"SRID=4326;POLYGON((2.3 41.3,2.7 41.3,2.7 41.7,2.3 41.7,2.3 41.3))";east
"SRID=4326;POLYGON((1.45 41.45,2.1 41.45,2.1 41.6,1.45 41.6,1.45 41.45))";crossing
"SRID=4326;POLYGON((1.45 41.45,1.7 41.45,1.7 41.7,1.45 41.7,1.45 41.45))";west`)
	q := Request{
		Left: Input{TableID: left.ID}, Right: Input{TableID: right.ID},
		SpatialPredicate: "within", TerritoryTableIDs: []string{id}, TerritoryCode: "080018",
	}
	out, err := Join(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	if out.TotalPairs != 1 || out.Matches[0].LeftOffset != 3 || out.Matches[0].RightOffset != 2 ||
		out.Left.EligibleRows != 1 || out.Right.EligibleRows != 1 ||
		!maps.Equal(out.Left.Excluded, map[string]int{"outside_territory": 1, "outside_territories": 2, "boundary_or_crossing": 1}) ||
		!maps.Equal(out.Right.Excluded, map[string]int{"outside_territory": 1, "boundary_or_crossing": 1}) {
		t.Fatal(out)
	}
	again, err := Join(t.Context(), root, out.Request)
	if err != nil || again.ResultSHA256 != out.ResultSHA256 {
		t.Fatal("territory join changed on replay", err)
	}
	q.Right = Input{TableID: installCSV(t, root, "points", "lat;lon\n41.5;1.5\n41.5;2.5\n41.5;2").ID}
	q.SpatialPredicate = ""
	q.PairRadiusM = 1
	q.TerritoryCode = "080023"
	got, err := Join(t.Context(), root, q)
	if err != nil || got.TotalPairs != 1 || got.Matches[0].LeftOffset != 2 || got.Matches[0].RightOffset != 1 {
		t.Fatal(got, err)
	}
	q.TerritoryCode = "080039"
	if _, err := Join(t.Context(), root, q); err == nil {
		t.Fatal("accepted a territory missing from the index")
	}
}

func TestTerritoryJoinValidation(t *testing.T) {
	root := t.TempDir()
	ids := []string{territoryTable(t, root, westTerritory)}
	for _, q := range []Request{
		{PairRadiusM: 1, TerritoryTableIDs: ids},
		{PairRadiusM: 1, TerritoryTableIDs: ids, TerritoryCode: "08001"},
		{PairRadiusM: 1, TerritoryTableIDs: ids, TerritoryCode: "08001a"},
		{SpatialPredicate: "within", TerritoryCode: "080018"},
		{PairRadiusM: 1, TerritoryCode: "080018", TerritoryTableIDs: make([]string, 17)},
		{Grain: "month", TerritoryCode: "080018", TerritoryTableIDs: ids},
		{SameMunicipality: true, TerritoryCode: "080018", TerritoryTableIDs: ids},
	} {
		if _, err := q.validate(); err == nil {
			t.Errorf("accepted %+v", q)
		}
	}
	index, err := LoadTerritories(t.Context(), root, ids)
	if err != nil {
		t.Fatal(err)
	}
	q := Request{PairRadiusM: 1, TerritoryCode: "080018", TerritoryTableIDs: ids}
	w, err := q.validate()
	if err != nil {
		t.Fatal(err)
	}
	if w.useTerritories(q, nil) == nil {
		t.Fatal("accepted a missing index")
	}
	if err := w.useTerritories(q, index); err != nil || w.territories != index {
		t.Fatal(err)
	}
	if err := w.useTerritories(Request{PairRadiusM: 1}, index); err != nil || w.territories != nil {
		t.Fatal("inherited a filter", err)
	}
	q.TerritoryTableIDs = []string{"other"}
	if w.useTerritories(q, index) == nil {
		t.Fatal("accepted different boundary IDs")
	}
}

func TestExpandedSampleJoinRejectsPlaceholderSourceDay(t *testing.T) {
	left := sample(Row{"data_registre": "2010-04-29T23:30:00Z"}, Row{"data_registre": "2010-04-28T23:30:00Z"})
	left.scope.Portal = "generalitat"
	left.scope.DatasetID = "q8hv-6y23"
	left.scope.SampleID = "sample"
	right := sample(Row{"date": "2010-04-29"}, Row{"date": "2010-04-30"})
	q := Request{Grain: "day", Timezone: "Europe/Madrid", Left: Input{TimeFields: []string{"data_registre"}, SourceTimezone: "UTC"}}
	got := runJoin(t, left, right, q, "")
	if got.TotalPairs != 1 || got.Matches[0].Bucket != "2010-04-29" || got.Matches[0].LeftOffset != 1 ||
		got.Left.Excluded["placeholder_time"] != 1 || len(got.Right.Excluded) != 0 {
		t.Fatal(got)
	}
	q.Grain = "year"
	annual := runJoin(t, left, right, q, "")
	if annual.TotalPairs != 2 || annual.Left.Excluded["placeholder_time"] != 1 {
		t.Fatal(annual)
	}
	left.scope.SampleID = ""
	if plain := runJoin(t, left, right, q, ""); plain.TotalPairs != 4 || len(plain.Left.Excluded) != 0 {
		t.Fatal("review changed regular table semantics", plain)
	}
	q.Left.SampleID = "same"
	q.Right.SampleID = "same"
	if _, err := q.validate(); err == nil {
		t.Fatal("self-join needs unique_pairs")
	}
}

func TestTerritoryJoinBarcelona(t *testing.T) {
	store, q := territoryAudit(t)
	q.TerritoryCode = "080193"
	q.TerritoryTableIDs = q.Right.TableIDs
	got, err := Join(t.Context(), store, q)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalPairs != 1 || got.Left.EligibleRows != 1 || got.Right.EligibleRows != 1 ||
		got.Left.Excluded["outside_territory"] != 946 || got.Right.Excluded["outside_territory"] != 946 ||
		got.Matches[0].LeftValues["codi_municipi"] != q.TerritoryCode || got.Matches[0].RightValues["codimuni"] != q.TerritoryCode ||
		got.Matches[0].RightValues["nommuni"] != "Barcelona" {
		t.Fatalf("unexpected result with %d pairs: left %+v, right %+v, matches %+v", got.TotalPairs, got.Left.Excluded, got.Right.Excluded, got.Matches)
	}
	t.Logf("Barcelona matched its own polygon. Excluded centres: %v, polygons: %v", got.Left.Excluded, got.Right.Excluded)
}
