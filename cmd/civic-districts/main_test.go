package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peterstace/simplefeatures/geom"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/research"
)

func shape(t *testing.T, code string, x1, x2 float64) district {
	t.Helper()
	poly := geom.NewSingleRingPolygonXY(x1, 0, x2, 0, x2, 250, x1, 250, x1, 0).AsGeometry()
	p, err := geom.Prepare(poly)
	if err != nil {
		t.Fatal(err)
	}
	return district{code: code, polygon: poly, shape: p}
}

func TestAttribution(t *testing.T) {
	for _, test := range []struct {
		name    string
		regions []district
		want    string
		area    float64
		hits    int
	}{
		{"larger", []district{shape(t, "01", 0, 100), shape(t, "02", 100, 250)}, "02", 37500, 2},
		{"tie", []district{shape(t, "02", 0, 125), shape(t, "01", 125, 250)}, "01", 31250, 2},
		{"touch", []district{shape(t, "02", 250, 500), shape(t, "01", 550, 700)}, "02", 0, 1},
		{"centre outside", []district{shape(t, "10", 225, 275)}, "10", 6250, 1},
		{"full", []district{shape(t, "01", 250, 500), shape(t, "03", 0, 250)}, "03", 62500, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := cell{east: 125, north: 125}
			if err := assign(&c, test.regions); err != nil {
				t.Fatal(err)
			}
			if test.regions[c.owner].code != test.want || c.overlap != test.area || c.candidates != test.hits {
				t.Fatalf("bad assignment %+v", c)
			}
			for i, r := range test.regions {
				if r.cells != bit(c.owner == i) {
					t.Fatalf("duplicate owner %+v", c)
				}
			}
		})
	}
	if assign(&cell{east: 125, north: 125}, []district{shape(t, "01", 251, 500)}) == nil {
		t.Fatal("unassigned cell accepted")
	}
}

func TestBoundaryChange(t *testing.T) {
	f := filepath.Join(t.TempDir(), "boundary.json")
	var rows []map[string]string
	for i := 1; i <= 10; i++ {
		rows = append(rows, map[string]string{"Codi_Districte": fmt.Sprintf("%02d", i), "nom_districte": "Name", "geometria_etrs89": "POLYGON((0 0, 0 1, 1 1, 1 0, 0 0))"})
	}
	write := func() string {
		b, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(f, b, 0600); err != nil {
			t.Fatal(err)
		}
		return snapshot.Hash(b)
	}
	pin := write()
	if _, err := readBoundary(f, pin); err != nil {
		t.Fatal(err)
	}
	rows[0]["Codi_Districte"] = "10"
	newPin := write()
	if _, err := readBoundary(f, pin); err == nil {
		t.Fatal("boundary substitution")
	}
	if _, err := readBoundary(f, newPin); err == nil {
		t.Fatal("duplicate district")
	}
}

func TestUnknownAndZero(t *testing.T) {
	var c counts
	row := strings.Split("a,h,1,1,0,0,1,1,1,1,1,,61,,5,3,1,4,,incomplete_bicing_roster,0,", ",")
	if joint, e := c.observe(row); e != nil || !joint {
		t.Fatalf("valid zero dropped: %v", e)
	}
	row[16] = "0"
	if _, err := c.observe(row); err == nil {
		t.Fatal("stale value retained")
	}
	row[14], row[15], row[19], row[20] = "0", "0", "missing_bicing_pair", ""
	if joint, e := c.observe(row); e != nil || joint {
		t.Fatalf("missing publication counted: %v", e)
	}
	row[6], row[7], row[8], row[12] = "0", "0", "0", ""
	if _, err := c.observe(row); err != nil {
		t.Fatal(err)
	}
	if c.cells != 3 || c.empty != 1 || c.joint != 1 || c.noiseReported != 2 || c.bikeUnknown != 3 || c.bikeReported != 1 {
		t.Fatalf("%+v", c)
	}
}

func TestPeriodsAndGaps(t *testing.T) {
	// Local 02:00 occurs at both 00Z and 01Z on 27 October 2024.
	a := audit{start: time.Date(2024, 10, 26, 23, 0, 0, 0, time.UTC), hours: make([]hour, 4), regions: []district{{code: "01", name: "D", cells: 2}}}
	for i := range a.hours {
		a.hours[i].byDistrict[0] = counts{cells: 2, noiseReported: 1, bikeReported: 1, noiseUsable: 1, bikeUsable: 1}
		if i == 0 || i == 3 {
			a.hours[i].byDistrict[0].joint = 1
		}
	}
	gaps := a.gaps()
	if len(gaps) != 1 || !slices.Equal(gaps[0], []string{"01", "no_joint_usable_cell", "2024-10-27T00:00:00Z", "2024-10-27T02:00:00Z", "2"}) {
		t.Fatalf("%v", gaps)
	}
	d := research.Dataset{Months: []research.MonthStats{{Month: "2024-10", Hours: 4}}}
	rows := a.profiles(d)
	if len(rows) != 3 || len(rows[2]) != len(strings.Split(profileHeader, ",")) || rows[2][16] != "25.000000" || rows[2][17] != "2" || rows[2][13] != "2" {
		t.Fatalf("%v", rows)
	}
	d.Months = []research.MonthStats{{Month: "2024-11", Hours: 720}, {Month: "2024-12", Hours: 744}, {Month: "2025-01", Hours: 744}}
	want := []period{{"2024", 0, 1464}, {"2025", 1464, 2208}, {"all", 0, 2208}}
	if !slices.Equal(periods(d)[3:], want) {
		t.Fatalf("%v", periods(d))
	}
}

func TestRescan(t *testing.T) {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, e := io.WriteString(w, "id,ordinal\na,1\nb,2\n"); e != nil {
		t.Fatal(e)
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "00-panel.csv.gz"), b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	f := research.File{Kind: "panel", SHA: snapshot.Hash(b.Bytes()), Bytes: int64(b.Len()), Rows: 2}
	check := func(ctx context.Context) error {
		return scan(ctx, dir, 0, f, "id,ordinal", func(i int, row []string) error {
			if row[1] != strconv.Itoa(i+1) {
				t.Fatalf("%v", row)
			}
			return nil
		})
	}
	if e := check(t.Context()); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(check(ctx), context.Canceled) {
		t.Fatal("context ignored")
	}
	f.Rows = 1
	if check(t.Context()) == nil {
		t.Fatal("extra rows")
	}
	f.Rows = 2
	f.SHA = snapshot.Hash(nil)
	if check(t.Context()) == nil {
		t.Fatal("changed table accepted")
	}
	if run(t.Context(), "missing", "id", "boundary", dir, io.Discard) == nil || fresh(dir) == nil {
		t.Fatal("existing directory allowed")
	}
}

func TestDistrictsReal(t *testing.T) {
	store, id, raw := os.Getenv("CIVIC_RESEARCH_STORE"), os.Getenv("CIVIC_RESEARCH_ID"), os.Getenv("CIVIC_RESEARCH_RAW")
	if store == "" || id == "" || raw == "" {
		t.Skip("set CIVIC_RESEARCH_STORE, CIVIC_RESEARCH_ID and CIVIC_RESEARCH_RAW for the private audit")
	}
	out := filepath.Join(t.TempDir(), "reports")
	var b bytes.Buffer
	if err := run(t.Context(), store, id, filepath.Join(raw, "BarcelonaCiutat_Districtes.json"), out, &b); err != nil {
		t.Fatal(err)
	}
	var rec receipt
	if err := json.Unmarshal(b.Bytes(), &rec); err != nil {
		t.Fatal(err)
	}
	for file, want := range rec.Files {
		data, err := os.ReadFile(filepath.Join(out, file))
		if err != nil || snapshot.Hash(data) != want {
			t.Fatalf("%s changed", file)
		}
		records, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if file == "grid.csv" && len(records)-1 != rec.Cells || file == "hourly.csv" && len(records)-1 != districtCount*rec.Hours {
			t.Fatalf("%s rows %d", file, len(records)-1)
		}
	}
	t.Log(b.String())
}
