package portaljoin

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestStreamSpatialTimeParity(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "left", "lat,lon,timestamp,site,name\n41.4,2.1,2024-10-27T02:25:00+02:00,01,A\n41.4,2.1,2024-10-27T02:01:00+01:00,01,B\n,2.1,2024-10-27T01:00:00Z,01,C")
	b := installCSV(t, root, "left", "lon,lat,timestamp,site,name\n2.1,41.4,2024-10-27T01:25:00Z,01,D\n2.1,41.4,2024-10-27T03:01:00Z,01,E\n2.1,41.4,broken,01,F\n2.1,41.4,2024-10-27T01:25:00Z,,G")
	r := installCSV(t, root, "right", "lat,lon,timestamp,site\n41.4,2.1,2024-10-27T00:01:00Z,01\n41.4,2.1,2024-10-27T01:01:00Z,01\n41.4,2.1,2024-10-27T01:02:00Z,1")
	q := Request{Left: Input{TableIDs: []string{a.ID, b.ID}, SpaceFields: []string{"lat", "lon"}, TimeFields: []string{"timestamp"}, MatchFields: []string{"site"}, Columns: []string{"name"}}, Right: Input{TableID: r.ID, MatchFields: []string{"site"}, Columns: []string{"timestamp"}}, PairRadiusM: 10, Grain: "hour", Start: "2024-10-27T02:00:00+02:00", End: "2024-10-27T03:00:00+01:00", Limit: 2}
	normal, err := Join(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	q.StreamLeft = true
	got, err := Join(t.Context(), root, q)
	if err != nil || got.Execution.Strategy != "stream_hash_rtree" || got.TotalPairs != 3 || got.TotalPairs != normal.TotalPairs || *got.MatchedBuckets != 2 || *got.DistinctPointPairs != 1 || *got.NextOffset != 2 || !reflect.DeepEqual(got.Matches, normal.Matches) || !reflect.DeepEqual(got.Right, normal.Right) || !maps.Equal(got.Left.Excluded, normal.Left.Excluded) {
		t.Fatal(got, err)
	}
	if got.Left.Time.Valid != 6 || got.Left.Space.Valid != 6 || got.Left.MatchedRows != 3 || got.Left.EligibleRows != 3 || got.Matches[0].LeftValues["name"] != "A" || got.Matches[1].LeftValues["name"] != "B" {
		t.Fatal(got)
	}
	q.Offset = *got.NextOffset
	last, err := Join(t.Context(), root, q)
	if err != nil || len(last.Matches) != 1 || last.Matches[0].LeftOffset != 3 || last.Matches[0].LeftValues["name"] != "D" || last.NextOffset != nil {
		t.Fatal(last, err)
	}
	q.Offset = 0
	out := filepath.Join(root, "out.ndjson")
	exported, err := Export(t.Context(), root, out, q)
	if err != nil || exported.Rows != 3 || exported.Result.ResultSHA256 != got.ResultSHA256 {
		t.Fatal(exported, err)
	}
	contents, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(contents)), "\n") {
		var m Match
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		names = append(names, m.LeftValues["name"].(string))
	}
	if !slices.Equal(names, []string{"A", "B", "D"}) {
		t.Fatal(names)
	}
}

func TestStreamPointsAgainstAreas(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "pts", "latitud_wgs84,longitud_wgs84,year,month,day\n41.5,1.5,2024,04,01\n41.5,2,2024,04,01\n41.5,1.5,2024,04,02\n41.5,1.5,2024,02,30")
	area := installCSV(t, root, "areas", "date;geometry\n2024-04-01;\"SRID=4326;POLYGON((1 41,2 41,2 42,1 42,1 41))\"")
	q := Request{StreamLeft: true, Left: Input{TableID: a.ID, SpaceFields: []string{"latitud_wgs84", "longitud_wgs84"}, TimeFields: []string{"year", "month", "day"}}, Right: Input{TableID: area.ID}, SpatialPredicate: "within", Grain: "day", IncludeIntersection: true}
	for relation, want := range map[string]int{"within": 1, "touches": 1, "covered_by": 2, "intersects": 2, "boundary_intersects": 1} {
		q.SpatialPredicate = relation
		got, err := Join(t.Context(), root, q)
		if err != nil || got.TotalPairs != want || got.Right.MatchedRows != 1 || got.Left.EligibleRows != 3 || got.Left.Excluded["invalid_time"] != 1 || got.Matches[0].Intersection["type"] != "Point" || got.Execution.Tested != 2 {
			t.Fatal(relation, got, err)
		}
	}
	q.SpatialPredicate = "within"
	q.TerritoryTableIDs = []string{territoryTable(t, root, westTerritory)}
	q.SameMunicipality = true
	q.SpatialPredicate = ""
	q.IncludeIntersection = false
	q.Right = Input{TableID: installCSV(t, root, "codes", "date,ine5\n2024-04-01,08001").ID}
	got, err := Join(t.Context(), root, q)
	if err != nil || got.TotalPairs != 1 || got.Matches[0].TerritoryCode != "080018" || got.Left.Excluded["boundary_or_crossing"] != 1 {
		t.Fatal(got, err)
	}
}

func TestStreamCompactClocks(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "left", "data,id\n20241027011000,1\n20241027021000,2\n20240331021000,3\n20241027031000,4")
	r := installCSV(t, root, "right", "timestamp,kind\n2024-10-26T23:10:00Z,x\n2024-10-27T02:30:00Z,y")
	q := Request{StreamLeft: true, Left: Input{TableID: a.ID, TimeFields: []string{"data"}, SourceTimezone: "Europe/Madrid"}, Right: Input{TableID: r.ID}, Grain: "hour", Timezone: "UTC"}
	got, err := Join(t.Context(), root, q)
	if err != nil || got.TotalPairs != 2 || got.Left.Excluded["invalid_time"] != 2 || got.Matches[0].Bucket != "2024-10-26T23:00:00Z" || got.Matches[1].LeftOffset != 3 {
		t.Fatal(got, err)
	}
	q.Left.SourceTimezone = ""
	if _, err := Join(t.Context(), root, q); err == nil {
		t.Fatal("guessed timezone")
	}
	q.Left.SourceTimezone = "UTC"
	for _, body := range []string{"data,id\n20241026231000,1\n2024-10-27,2", "data,id\n2024-10-26T00:00:00,1"} {
		q.Left.TableID = installCSV(t, root, "left", body).ID
		dest := filepath.Join(root, "invalid.ndjson")
		var e *snapshot.Error
		if _, err := Export(t.Context(), root, dest, q); !errors.As(err, &e) || e.Code != "insufficient_precision" {
			t.Fatal(err)
		}
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Fatal("published partial rows")
		}
	}
}

func TestStreamBeyondLegacyCap(t *testing.T) {
	if testing.Short() {
		t.Skip("full 500001 row stream")
	}
	root := t.TempDir()
	const n = 500001
	a := installCSV(t, root, "left", "lat,lon,year\n"+strings.Repeat("41.2,2.2,2024\n", n))
	b := installCSV(t, root, "right", "lat,lon,year\n41.2,2.2,2024\n41.2,2.2,2023")
	q := Request{StreamLeft: true, Left: Input{TableID: a.ID, SpaceFields: []string{"lat", "lon"}, TimeFields: []string{"year"}}, Right: Input{TableID: b.ID}, PairRadiusM: 1, Grain: "year", Offset: n - 1}
	got, err := Join(t.Context(), root, q)
	if err != nil || got.TotalPairs != n || got.Matches[0].LeftOffset != n-1 || got.Left.MatchedRows != n || got.Right.MatchedRows != 1 || got.Execution.Tested != n || got.Execution.KeyGroups != 2 {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Join(ctx, root, q); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestStreamValidation(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "left", "lat,lon,year,id,hidden\n41.2,2.2,2024,1,X", "lat", "lon", "year", "id")
	b := installCSV(t, root, "right", "lat,lon,year\n41.2,2.2,2024")
	q := Request{StreamLeft: true, Left: Input{TableID: a.ID, SpaceFields: []string{"lat", "lon"}, TimeFields: []string{"year"}}, Right: Input{TableID: b.ID}, PairRadiusM: 1, Grain: "year"}
	for _, change := range []func(*Request){
		func(q *Request) { q.Left.SpaceFields = nil },
		func(q *Request) { q.Left.SpaceFields = []string{"lon", "lat"} },
		func(q *Request) { q.Left.TimeFields = nil },
		func(q *Request) { q.Left.TimeFields = []string{"id"} },
		func(q *Request) { q.Left.CRS = spaceUTM },
		func(q *Request) { q.Left.Columns = []string{"hidden"} },
		func(q *Request) { q.Left.SnapshotID = a.ID },
		func(q *Request) { q.UniquePairs = true; q.Right = q.Left },
		func(q *Request) { q.Right.TableID = a.ID },
	} {
		bad := q
		change(&bad)
		if _, err := Join(t.Context(), root, bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestStreamMunicipalityWidthAndMidnightDates(t *testing.T) {
	root := t.TempDir()
	left := installCSV(t, root, "left", "ine,date\n08019,2024-04-01T00:00:00\n080193,2024-04-01T00:00:00\n080194,2024-04-01T00:00:00")
	right := installCSV(t, root, "right", "ine6,date\n080193,2024-04-01")
	q := Request{Left: Input{TableID: left.ID, MunicipalityField: "ine", TimeFields: []string{"date"}, SourceTimezone: "Europe/Madrid"}, Right: Input{TableID: right.ID}, Grain: "day", Timezone: "UTC", SameMunicipality: true}
	want, err := Join(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	q.StreamLeft = true
	got, err := Join(t.Context(), root, q)
	if err != nil || !reflect.DeepEqual(got.Matches, want.Matches) || !maps.Equal(got.Left.Excluded, want.Left.Excluded) || got.TotalPairs != 1 || got.Left.Excluded["invalid_municipality"] != 1 || got.Matches[0].LeftOffset != 1 || got.Matches[0].Bucket != "2024-04-01" || got.Left.Municipality.Kind != "ine6" || got.Left.Time.Kind != "day" {
		t.Fatal(got, err)
	}
	q.SameMunicipality = false
	q.Left = Input{TableID: installCSV(t, root, "dated", "date,site\n1/4/2024 01:00,A\n1/4/2024 06:00,B").ID, TimeFields: []string{"date"}, SourceTimezone: "Europe/Madrid"}
	got, err = Join(t.Context(), root, q)
	if err != nil || got.TotalPairs != 1 || got.Matches[0].LeftOffset != 1 || got.Left.Time.Kind != "hour" {
		t.Fatal(got, err)
	}
}

func TestStreamParquetTimestampAndNulls(t *testing.T) {
	type observation struct {
		Lat       *float64 `parquet:"lat,optional"`
		Lon       float64  `parquet:"lon"`
		Timestamp int64    `parquet:"timestamp,timestamp(microsecond:utc)"`
		Label     *string  `parquet:"label,optional"`
	}
	root := t.TempDir()
	lat, blank := 41.2, ""
	data := []observation{{&lat, 2.1, 3600000000, nil}, {nil, 2.1, 3600000000, nil}, {&lat, 2.1, 3600000000, &blank}}
	left := installParquet(t, root, "sample", parquetBytes(t, data))
	right := installCSV(t, root, "other", "lat,lon,timestamp\n41.2,2.1,1970-01-01T01:15:00Z")
	q := Request{StreamLeft: true, Left: Input{TableID: left.ID, SpaceFields: []string{"lat", "lon"}, TimeFields: []string{"timestamp"}, Columns: []string{"label"}}, Right: Input{TableID: right.ID}, PairRadiusM: 1, Grain: "hour", Timezone: "UTC"}
	got, err := Join(t.Context(), root, q)
	if err != nil || got.TotalPairs != 2 || got.Left.Excluded["missing_space"] != 1 || got.Matches[0].LeftValues["label"] != nil || got.Matches[1].LeftValues["label"] != "" {
		t.Fatal(got, err)
	}
}
