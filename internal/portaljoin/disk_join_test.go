package portaljoin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestDiskGridStableOutput(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	const header = "lat,lon,timestamp,municipality_code,site_id,label\n"
	// The points alternate between cells. A spatial scan must restore
	// source offsets within each left row before pagination and export.
	a := installCSV(t, root, "left", header+
		"41.4,2.1,2024-10-27T00:12:34Z,08019,01,A\n"+
		"41.4,2.1,2024-10-27T01:12:34Z,080193,01,B\n"+
		"41.4,2.1,2024-10-27T00:01:00Z,080194,01,C\n"+
		",2.1,2024-10-27T00:01:00Z,08019,01,D")
	b := installCSV(t, root, "right", header+
		"41.3999,2.1,2024-10-27T02:25:00+02:00,080193,01,X\n"+
		"41.4001,2.1,2024-10-27T02:25:00+02:00,08019,01,Y\n"+
		"41.4001,2.1,2024-10-27T02:25:00+02:00,080194,01,Z\n"+
		"41.4,2.1,2024-10-27T02:25:00+02:00,080193,1,E")
	c := installCSV(t, root, "right", header+
		"41.4,2.1,2024-10-27T02:25:00+01:00,080193,01,L\n"+
		"41.3999,2.1,2024-10-27T02:25:00+02:00,080193,01,M\n"+
		"41.4001,2.1,2024-10-27T02:25:00+01:00,080194,01,N\n"+
		"41.4,2.1,2024-10-27T02:25:00+01:00,080193,,O")
	in := Input{TimeFields: []string{"timestamp"}, SpaceFields: []string{"lat", "lon"}, MunicipalityField: "municipality_code", MatchFields: []string{"site_id"}, Columns: []string{"label"}}
	q := Request{Left: in, Right: in, PairRadiusM: 15, Grain: "hour", SameMunicipality: true, Limit: 3}
	q.Left.TableID = a.ID
	q.Right.TableIDs = []string{b.ID, c.ID}
	want, err := Export(ctx, root, filepath.Join(root, "materialized"), q)
	if err != nil || want.Rows != 7 {
		t.Fatal(want, err)
	}
	q.DiskIndex = true
	got, err := Export(ctx, root, filepath.Join(root, "disk"), q)
	if err != nil || got.SHA256 != want.SHA256 || got.Rows != want.Rows || got.Result.Execution.Strategy != "disk_sorted_grid" || got.Result.Execution.DiskBytes <= 0 || *got.Result.MatchedBuckets != 2 || *got.Result.DistinctPointPairs != 3 || got.Result.Left.MatchedRows != 3 || got.Result.Right.MatchedRows != 5 || !maps.Equal(got.Result.Right.Excluded, want.Result.Right.Excluded) {
		t.Fatal(got, err)
	}
	compat, err := CheckCompatibility(ctx, root, CompatibilityRequest{Mode: "exact", Request: q})
	if err != nil || compat.JoinResultSHA256 != got.Result.ResultSHA256 || compat.Cardinality != "many_to_many" {
		t.Fatal(compat, err)
	}
	var matches []Match
	for {
		page, err := Join(ctx, root, q)
		if err != nil {
			t.Fatal(err)
		}
		matches = append(matches, page.Matches...)
		if page.NextOffset == nil {
			break
		}
		q.Offset = *page.NextOffset
	}
	raw, err := os.ReadFile(filepath.Join(root, "materialized"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(matches) != len(lines) {
		t.Fatal(matches)
	}
	for i, m := range matches {
		b, err := json.Marshal(m)
		if err != nil || string(b) != lines[i] {
			t.Fatal(m, lines[i], err)
		}
	}
}

func TestDiskNullEqualityAndNoEligible(t *testing.T) {
	type rightRow struct {
		Key   *string `parquet:"site_id,optional"`
		Label *string `parquet:"label,optional"`
	}
	root := t.TempDir()
	id, one, empty := "01", "1", ""
	a := installCSV(t, root, "left", "site_id,label\n01,A\n01,B\n,unknown")
	r := installParquet(t, root, "right", parquetBytes(t, []rightRow{{&id, &empty}, {nil, &id}, {&id, nil}, {&empty, &one}, {&one, &id}}))
	q := Request{Left: Input{TableID: a.ID, MatchFields: []string{"site_id"}, Columns: []string{"label"}}, Right: Input{TableID: r.ID, MatchFields: []string{"site_id"}, Columns: []string{"label"}}}
	want, err := Join(t.Context(), root, q)
	if err != nil || want.TotalPairs != 4 {
		t.Fatal(want, err)
	}
	q.DiskIndex = true
	got, err := Join(t.Context(), root, q)
	if err != nil || !reflect.DeepEqual(got.Matches, want.Matches) || got.Execution.Strategy != "disk_sorted" || got.Right.MatchedRows != 2 || got.Right.Excluded["missing_key"] != 2 {
		t.Fatal(got, err)
	}
	q.Right.TableID = installCSV(t, root, "right", "site_id,label\n,x").ID
	no, err := CheckCompatibility(t.Context(), root, CompatibilityRequest{Request: q})
	if err != nil || no.Status != "no_eligible_rows" || *no.TotalPairs != 0 || no.Execution.DiskRuns != 0 {
		t.Fatal(no, err)
	}
}

func TestDiskClockAndTown(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "left", "timestamp,ine5\n2024-10-27T01:00:00Z,08019\n2024-10-27T02:00:00Z,08019")
	b := installCSV(t, root, "right", "data,ine6\n20241027025959,080193\n20241027030000,080193\n20241027030100,080194")
	q := Request{DiskIndex: true, Left: Input{TableID: a.ID, TimeFields: []string{"timestamp"}, MunicipalityField: "ine5"}, Right: Input{TableID: b.ID, TimeFields: []string{"data"}, MunicipalityField: "ine6", SourceTimezone: "Europe/Madrid"}, SameMunicipality: true, Grain: "hour"}
	got, err := Join(t.Context(), root, q)
	if err != nil || got.TotalPairs != 2 || got.Right.Excluded["invalid_time"] != 1 || *got.MatchedBuckets != 1 || got.Matches[0].MunicipalityCode != "08019" || got.Matches[0].Bucket != "2024-10-27T03:00:00+01:00" {
		t.Fatal(got, err)
	}
	q.Right.SourceTimezone = ""
	if _, err := Join(t.Context(), root, q); err == nil {
		t.Fatal("guessed floating clock timezone")
	}
	q.Right.TableID = installCSV(t, root, "right", "data,ine6\n2024-10-27,080193").ID
	v, err := CheckCompatibility(t.Context(), root, CompatibilityRequest{Request: q})
	if err != nil || v.Status != "insufficient_precision" || v.TotalPairs != nil {
		t.Fatal(v, err)
	}
}

func TestDiskMunicipalityAssignment(t *testing.T) {
	root := t.TempDir()
	id := territoryTable(t, root, westTerritory)
	left := installCSV(t, root, "codes", "year,ine5\n2024,08001\n2023,08001")
	right := installCSV(t, root, "points", "year,lat,lon\n2024,41.5,1.5\n2024,41.5,2\n2024,41.5,2.1")
	q := Request{DiskIndex: true, SameMunicipality: true, Grain: "year", TerritoryTableIDs: []string{id}, Left: Input{TableID: left.ID, MunicipalityField: "ine5", TimeFields: []string{"year"}}, Right: Input{TableID: right.ID, SpaceFields: []string{"lat", "lon"}, TimeFields: []string{"year"}}}
	got, err := Join(t.Context(), root, q)
	if err != nil || got.TotalPairs != 1 || got.Matches[0].TerritoryCode != "080018" || got.Right.Excluded["outside_territories"] != 1 || got.Right.Excluded["boundary_or_crossing"] != 1 {
		t.Fatal(got, err)
	}
}

func TestDiskInvalidCleanupAndTamper(t *testing.T) {
	root, tmp := t.TempDir(), t.TempDir()
	a := installCSV(t, root, "left", "lat,lon,year\n41.4,2.1,2024")
	b := installCSV(t, root, "right", "lat,lon,year\n41.4,2.1,2024\n41.4,2.1,2024")
	t.Setenv("TMPDIR", tmp)
	q := Request{DiskIndex: true, Left: Input{TableID: a.ID, SpaceFields: []string{"lat", "lon"}, TimeFields: []string{"year"}}, Right: Input{TableID: b.ID, SpaceFields: []string{"lat", "lon"}, TimeFields: []string{"year"}}, PairRadiusM: 1, Grain: "year"}
	for _, change := range []func(*Request){
		func(q *Request) { q.StreamLeft = true },
		func(q *Request) { q.UniquePairs = true },
		func(q *Request) { q.SpatialPredicate = "intersects"; q.PairRadiusM = 0 },
		func(q *Request) { q.Right.TimeFields = nil },
		func(q *Request) { q.Right.Columns = []string{"absent"} },
		func(q *Request) { q.Right.SpaceFields = nil },
		func(q *Request) { q.Right.CaptureIDs = []string{a.ID} },
		func(q *Request) { q.Left.SpaceFields = []string{"lon", "lat"} },
		func(q *Request) { q.Left.TableID = b.ID },
	} {
		bad := q
		change(&bad)
		if _, err := Join(t.Context(), root, bad); err == nil {
			t.Fatal("invalid request accepted", bad)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := run(ctx, root, q, func(m Match) error { cancel(); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	path := filepath.Join(root, tableDir, a.ID, "source")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("lat,lon,year\n41.4,2.1,2023"), 0600); err != nil {
		t.Fatal(err)
	}
	var e *snapshot.Error
	dest := filepath.Join(root, "matches")
	if _, err := Export(t.Context(), root, dest, q); !errors.As(err, &e) || e.Code != "digest_mismatch" {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("partial output")
	}
	if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
		t.Fatal("index leak", files, err)
	}
}

func TestDiskBothSidesAboveMaterializedLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("full disk index over two large inputs")
	}
	root := t.TempDir()
	const n = 500001
	input := func(name string) Input {
		var rows strings.Builder
		rows.WriteString("lat,lon,year,key,tag\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&rows, "41.4,2.1,2024,%06d,%s\n", i%250000, name)
		}
		id := installCSV(t, root, name, rows.String()).ID
		return Input{TableID: id, TimeFields: []string{"year"}, SpaceFields: []string{"lat", "lon"}, MatchFields: []string{"key"}, Columns: []string{"tag"}}
	}
	// Three rows use key 0. Every other key occurs twice on each side.
	const expected = 3*3 + (250000-1)*4
	q := Request{DiskIndex: true, Left: input("left"), Right: input("right"), PairRadiusM: 1, Grain: "year", Offset: expected - 3}
	got, err := Join(t.Context(), root, q)
	if err != nil || got.Execution.DiskRuns < 2 || got.Execution.KeyGroups != 250000 || got.TotalPairs != expected || *got.DistinctPointPairs != 1 || got.Left.MatchedRows != n || got.Right.MatchedRows != n || got.NextOffset != nil || len(got.Matches) != 3 {
		t.Fatal(got, err)
	}
	for i, m := range got.Matches {
		if m.LeftOffset != n-1 || m.RightOffset != i*250000 || m.LeftValues["tag"] != "left" || m.RightValues["tag"] != "right" {
			t.Fatal(m)
		}
	}
}

func TestDiskBudgetAndCandidateCap(t *testing.T) {
	stats := &Stats{DiskBytes: diskBudget}
	if _, err := (diskWriter{stats: stats}).Write([]byte("X")); err == nil {
		t.Fatal("disk byte budget")
	}
	d := &diskIndex{stats: &Stats{Tested: 20000000}}
	defer d.close()
	if err := d.init(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := d.add("x", &keyed{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.merge(t.Context()); err != nil {
		t.Fatal(err)
	}
	var e *snapshot.Error
	if err := d.candidates(t.Context(), "x", Point{}, diskGrid{}, func(diskPosting) error { t.Fatal("excess pair"); return nil }); !errors.As(err, &e) || e.Code != "budget_exceeded" {
		t.Fatal(err)
	}
}
