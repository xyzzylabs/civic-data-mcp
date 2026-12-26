package cadastre

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestBarcelonaArchive(t *testing.T) {
	path := os.Getenv("CIVIC_CADASTRE_ZIP")
	if path == "" {
		t.Skip("requires the pinned Barcelona archive")
	}
	root := os.Getenv("CIVIC_CADASTRE_TARGET")
	if root == "" {
		root = t.TempDir()
	}
	r, err := Import(t.Context(), root, path, strings.NewReader(`{"municipality":"Barcelona","access_date":"2026-12-25","sha256":"d0109c0cb7e95b80ec29f8a8ca27e9fb999dde8fcddd41d6346a5bd66984fac8"}`))
	if err != nil {
		t.Fatal(err)
	}
	count, past := 0, 0
	for year, n := range r.YearCounts {
		v, _ := strconv.Atoi(year)
		if v >= 1800 && v <= 2026 {
			count += n
			if v < 1980 {
				past += n
			}
		}
	}
	if b, err := json.Marshal(r); err == nil {
		t.Logf("%s", b)
	}
	if r.Buildings != 69911 || r.Parts != 319559 || count != 62281 || past != 51562 {
		t.Fatal(r.Buildings, r.Parts, count, past)
	}
}

func TestBarcelonaCrop(t *testing.T) {
	root := os.Getenv("CIVIC_CADASTRE_STORE")
	if root == "" {
		t.Skip("requires saved Barcelona capture")
	}
	r, err := lookup(t.Context(), root, "08900-BARCELONA", "d0109c0cb7e95b80ec29f8a8ca27e9fb999dde8fcddd41d6346a5bd66984fac8")
	if err != nil || r.ID == "" {
		t.Fatal(err)
	}
	q := Request{ID: r.ID, Kind: "BuildingPart", CRS: r.CRS, BBox: []float64{429460, 4581004, 431760, 4583694}, Filter: "first_vertex", Positive: true, Limit: 2}
	got, err := Read(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(got.Total, got.Features, got.Holes)
	if got.Holes != 4261 || got.Total != 40960 || len(got.Rows) != 2 || got.Rows[0].ParentDate == nil {
		t.Fatal("unexpected crop")
	}
	q.Filter = "intersects"
	more, err := Read(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(more.Total, more.Features, more.Holes)
	if more.Total != 41319 || more.Holes != 4346 {
		t.Fatal("intersection excluded first-vertex hits")
	}
}
