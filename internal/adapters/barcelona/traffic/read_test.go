package traffic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const (
	statesCSV = "2024_04_Abril_TRAMS_TRAMS.csv"
	travelCSV = "2024_04_Abril_ITINERARIS_ITINERARIS.csv"
	stateRows = "idTram,data,estatActual,estatPrevist\n" +
		"1,20240401030501,6,0\n" +
		"001,20240401000405,0,6\n" +
		"001,20240401025500,1,6\n" +
		"2,20240401021000,5,0\n" +
		"3,20240401020500,2,6\n"
	mapRows = "Tram,Descripció,Coordenades\n" +
		"001,Street,\"2.10,41.35,2.12,41.36,2.11,41.38\"\n" +
		"2,Invalid,\"41.3,2.1,41.4,2.2\"\n" +
		"3,Degenerate,\"2.1,41.35,2.1,41.35\"\n"
	travelRows = "idTram,infoDisponible,data,tempsActual,tempsPrevist,tempsRecorregutFutur,factorReferenciaActual,tendencia\n" +
		"1,0,20240401000500,200,12,43,1,1\n" +
		"1,1,20240401000512,0,99,1,1,2\n" +
		"1,1,20240401000600,-1,12,-1,1,1\n" +
		"1,1,20240401020300,133,999,1,1,2\n" +
		"2,1,20240401020300,90,8,2,0,1\n"
)

func fixture(t *testing.T, dir, file, rows, geometry string, change func(string) string) string {
	t.Helper()
	adapter, _ := tabular.Adapter(file)
	start, _, _ := snapshot.Month(strings.Replace(file[:7], "_", "-", 1), clock)
	m, err := adapter.Describe(snapshot.Pin{File: file, Synthetic: true}, start)
	if err != nil {
		t.Fatal(err)
	}
	fields := stateFields
	extras := `[{"key":"03.estatActual","value":"Estat actual del tram"},{"key":"*03.Tercer valor","value":"0 = sense dades (sensor no està funcionant) / 1 = molt fluid / 2 = fluid / 3 = dens / 4 = molt dens / 5 = congestió / 6 = tallat"}]`
	files := map[string]string{file: rows}
	if strings.HasSuffix(file, "_ITINERARIS_ITINERARIS.csv") {
		fields = travelFields
		extras = `[{"key":"04.tempsActual","value":"Temps actual en segons"},{"key":"02.infoDisponible","value":"0 = no disponible / 1 = disponible"}]`
	} else {
		files[mapFile] = geometry
	}
	meta := fmt.Sprintf(`{"success":true,"result":{"id":%q,"resources":[{"id":%q,"name":%q,"format":"CSV"}],"extras":%s}}`, m.DatasetID, m.DistributionID, file, extras)
	if change != nil {
		meta = change(meta)
	}
	files[fields] = meta
	var pins []snapshot.Pin
	for name, s := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		pins = append(pins, snapshot.Pin{File: name, SHA256: snapshot.Hash([]byte(s)), Synthetic: true})
	}
	b, err := json.Marshal(map[string]any{"access_date": "2026-12-18", "inputs": pins})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "pins.json")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func loadFixture(t *testing.T, file, rows string) (string, Request) {
	t.Helper()
	root, dir := t.TempDir(), t.TempDir()
	pins := fixture(t, dir, file, rows, mapRows, nil)
	q, err := Import(t.Context(), root, pins, dir, file)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := Import(t.Context(), root, pins, dir, file)
	if err != nil || q != replay {
		t.Fatalf("import replay %#v %v", replay, err)
	}
	return root, q
}

func TestStateHistory(t *testing.T) {
	root, q := loadFixture(t, statesCSV, stateRows)
	r, err := Read(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	if r.Source != "TRAMS" || r.ExpectedHours != 720 || r.ReportedHours != 3 || r.CurrentHours != 2 || r.MissingHours != 718 || r.IDs != 4 || r.CurrentIDs != 4 || r.ExcludedClockRows != 0 ||
		r.Summary.Rows != 5 || r.Summary.Current != 4 || r.Summary.Travel != nil || r.Summary.First != "20240401000405" || r.Summary.Last != "20240401030501" ||
		*r.Summary.States != (States{NoData: 1, Closed: 1, VeryFree: 1, Free: 1, Congestion: 1, LevelRows: 3, LocatedCurrent: 1}) {
		t.Fatalf("unexpected state counts %+v", r)
	}
	if r.Geometry.InvalidLines != 2 || r.Geometry.ReferenceIDs != 3 || !slices.Equal(r.Geometry.MissingIDs, []string{"1", "2", "3"}) || r.Geometry.Line != nil {
		t.Fatalf("geometry %+v", r.Geometry)
	}
	if r.Next != 3 || len(r.Hours) != 3 || r.Hours[2].Counts.Current != 3 || len(r.Gaps) != 3 || r.Gaps[0].Reason != "no_current" ||
		r.Gaps[1] != (Gap{"2024-04-01T01:00:00+02:00", "2024-04-01T02:00:00+02:00", "no_rows"}) || r.Gaps[2].End != "2024-05-01T00:00:00+02:00" {
		t.Fatalf("hours %+v gaps %+v", r.Hours, r.Gaps)
	}
	if !r.Evidence.Synthetic || len(r.Evidence.Inputs) != 3 || r.Evidence.Inputs[0].SHA256 != snapshot.Hash([]byte(stateRows)) {
		t.Fatalf("evidence %+v", r.Evidence)
	}
	again, err := Read(t.Context(), root, r.Evidence.Request)
	if err != nil || !reflect.DeepEqual(r, again) {
		t.Fatalf("receipt replay: %v", err)
	}
	again.Evidence.OutputSHA256 = ""
	b, _ := json.Marshal(again)
	if snapshot.Hash(b) != r.Evidence.OutputSHA256 {
		t.Fatal("output pin")
	}
	q.ID = "001"
	q.Offset = 719
	selected, err := Read(t.Context(), root, q)
	if err != nil || selected.Next != 0 || len(selected.Hours) != 1 || selected.Summary.Current != 1 ||
		!reflect.DeepEqual(selected.Geometry.Line, [][]float64{{2.1, 41.35}, {2.12, 41.36}, {2.11, 41.38}}) ||
		selected.Evidence.RequestSHA256 == r.Evidence.RequestSHA256 {
		t.Fatalf("selected %+v %v", selected, err)
	}
}

func TestTravelTime(t *testing.T) {
	root, q := loadFixture(t, travelCSV, travelRows)
	r, err := Read(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	want := Travel{Unavailable: 1, UnavailablePositive: 1, AvailableNonpositive: 2, TotalSeconds: 223, MinSeconds: 90, MaxSeconds: 133}
	if r.Geometry != nil || r.Summary.States != nil || r.Source != "ITINERARIS" || r.Summary.Rows != 5 || r.Summary.Current != 2 || *r.Summary.Travel != want ||
		r.CurrentHours != 1 || r.ReportedHours != 2 || r.Hours[0].Counts.Travel.TotalSeconds != 0 || r.Hours[2].Counts.Travel.TotalSeconds != 223 {
		t.Fatalf("unexpected travel time %+v", r)
	}
	q.GeometryID = q.SnapshotID
	if _, err := Read(t.Context(), root, q); err == nil {
		t.Fatal("accepted itinerary crosswalk")
	}
}

func TestImportRejects(t *testing.T) {
	for _, tc := range []struct {
		name, file, rows, geometry string
		change                     func(string) string
	}{
		{"code", statesCSV, strings.Replace(stateRows, ",6,0", ",7,0", 1), mapRows, nil},
		{"duplicate time", statesCSV, stateRows + "1,20240401030501,2,0\n", mapRows, nil},
		{"duplicate key", statesCSV, stateRows, mapRows + "001,Duplicate,none\n", nil},
		{"outside month", statesCSV, strings.Replace(stateRows, "20240401", "20240501", 1), mapRows, nil},
		{"invalid date", statesCSV, strings.Replace(stateRows, "20240401", "20240431", 1), mapRows, nil},
		{"flag", travelCSV, strings.Replace(travelRows, "1,0,2024", "1,2,2024", 1), "", nil},
		{"unit", travelCSV, travelRows, "", func(s string) string { return strings.Replace(s, "segons", "minuts", 1) }},
		{"legend", statesCSV, stateRows, mapRows, func(s string) string { return strings.Replace(s, "tallat", "unknown", 1) }},
		{"distribution", statesCSV, stateRows, mapRows, func(s string) string { return strings.Replace(s, statesCSV, "other.csv", 1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			pins := fixture(t, dir, tc.file, tc.rows, tc.geometry, tc.change)
			if _, err := Import(t.Context(), t.TempDir(), pins, dir, tc.file); err == nil {
				t.Fatal("bad input accepted")
			}
		})
	}
}

func TestRequestAndDigestChecks(t *testing.T) {
	root, q := loadFixture(t, statesCSV, stateRows)
	for _, mutate := range []func(*Request){
		func(q *Request) { q.Offset = -1 }, func(q *Request) { q.Offset = 720 }, func(q *Request) { q.Limit = 21 }, func(q *Request) { q.Limit = 0 },
		func(q *Request) { q.RoadClock = "UTC" }, func(q *Request) { q.ID = "404" }, func(q *Request) { q.SnapshotID = "../x" },
		func(q *Request) { q.GeometryID = q.SnapshotID }, func(q *Request) { q.MetadataID = q.SnapshotID },
	} {
		invalid := q
		mutate(&invalid)
		if _, err := Read(t.Context(), root, invalid); err == nil {
			t.Fatalf("invalid request %+v", invalid)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(ctx, root, q); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation %v", err)
	}
	for _, tc := range []struct{ id, name string }{{q.SnapshotID, "source.csv"}, {q.GeometryID, "source.csv"}, {q.MetadataID, "source.json"}, {q.SnapshotID, "index.json"}} {
		path := filepath.Join(root, "traffic", tc.id, tc.name)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, []byte("altered"), 0600); err != nil {
			t.Fatal(err)
		}
		var se *snapshot.Error
		if _, err = Read(t.Context(), root, q); !errors.As(err, &se) || se.Code != "digest_mismatch" {
			t.Fatalf("expected mismatch, got %v", err)
		}
		if err = os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFallBackGapAndSelection(t *testing.T) {
	const csv = "idTram,data,estatActual,estatPrevist\n" +
		"1,20241027010500,1,0\n" +
		"1,20241027020500,2,0\n" +
		"1,20241027030500,0,0\n" +
		"2,20241027010500,1,0\n"
	root, q := loadFixture(t, "2024_10_Octubre_TRAMS_TRAMS.csv", csv)
	q.Offset, q.Limit = 625, 4
	r, err := Read(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	want := Gap{"2024-10-27T02:00:00+02:00", "2024-10-27T03:00:00+01:00", "ambiguous_local_hour"}
	if r.ExpectedHours != 745 || r.ExcludedClockRows != 1 || r.Summary.Rows != 3 || !slices.Contains(r.Gaps, want) ||
		r.Hours[1].Start != want.Start || r.Hours[2].Start != "2024-10-27T02:00:00+01:00" || r.Hours[1].Counts.Rows != 0 || r.Hours[2].Counts.Rows != 0 || r.Gaps[2].Reason != "no_current" {
		t.Fatalf("unexpected fall-back counts %+v", r)
	}
	q.ID = "2"
	sel, err := Read(t.Context(), root, q)
	if err != nil || sel.ExcludedClockRows != 0 || slices.Contains(sel.Gaps, want) || sel.Gaps[1].Reason != "no_rows" {
		t.Fatalf("other ID inherited the clock exclusion %+v %v", sel, err)
	}
}

func TestIndexReuseAndIsolation(t *testing.T) {
	root, q := loadFixture(t, travelCSV, travelRows)
	r, err := Read(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	key := indexKey{q.SnapshotID, q.MetadataID, q.GeometryID, q.RoadClock}
	idx := months.lookup(key)
	if idx == nil {
		t.Fatal("missing index")
	}
	r.Summary.Travel.TotalSeconds = 0
	r.Hours[2].Counts.Travel.TotalSeconds = 0
	q.Offset = 2
	page, err := Read(t.Context(), root, q)
	if err != nil || months.lookup(key) != idx || page.Summary.Travel.TotalSeconds != 223 || page.Hours[0].Counts.Travel.TotalSeconds != 223 {
		t.Fatalf("mutable index or no page reuse %+v, %v", page, err)
	}
	q.ID = "1"
	one, err := Read(t.Context(), root, q)
	if err != nil || months.lookup(key) != idx || one.Summary.Rows != 4 || one.Summary.First != "20240401000500" || one.Hours[0].Counts.Travel.TotalSeconds != 133 {
		t.Fatalf("segment lookup %+v, %v", one, err)
	}
	if _, err := Read(t.Context(), t.TempDir(), q); err == nil {
		t.Fatal("cache bypassed verification in another store")
	}
	var c monthCache
	a, b, d := indexKey{data: "a"}, indexKey{data: "b"}, indexKey{data: "d"}
	c.store(a, idx)
	c.store(b, idx)
	c.lookup(a)
	c.store(d, idx)
	if c.lookup(a) == nil || c.lookup(b) != nil || c.lookup(d) == nil {
		t.Fatal("LRU did not retain the two most recent editions")
	}
}
