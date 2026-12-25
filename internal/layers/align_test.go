package layers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func testWindow(t *testing.T, q Request) *run {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	r := &run{q: q, loc: loc}
	if err = r.validate(); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestJoinDSTAndCursor(t *testing.T) {
	q := Request{IDs: []string{strings.Repeat("a", 64)}, Grain: "hour", Start: "2025-10-26T00:00:00+02:00", End: "2025-10-27T00:00:00+01:00", Limit: 2}
	r := testWindow(t, q)
	if r.out.Buckets != 25 || stamp(r.edges[2]) != "2025-10-26T02:00:00+02:00" || stamp(r.edges[3]) != "2025-10-26T02:00:00+01:00" {
		t.Fatal(r.edges)
	}
	q.Cursor = r.out.Next
	r = testWindow(t, q)
	if r.pos != 2 {
		t.Fatal(r.pos)
	}
	r.q.Radius = 500
	r.q.Lat = 41.387
	r.q.Lon = 2.17
	if r.validate() == nil {
		t.Fatal("cursor reused across areas")
	}
	q.Start, q.End, q.Cursor = "2025-03-30T00:00:00+01:00", "2025-03-31T00:00:00+02:00", ""
	if testWindow(t, q).out.Buckets != 23 {
		t.Fatal("spring gap")
	}
	q.Grain = "day"
	if testWindow(t, q).out.Buckets != 1 {
		t.Fatal("short day not respected")
	}
	for _, edit := range []func(*Request){
		func(q *Request) { q.Start = "2025-03-30T00:00:00+02:00" },
		func(q *Request) { q.End = q.Start },
		func(q *Request) { q.Grain = "month" },
		func(q *Request) { q.IDs = append(q.IDs, q.IDs[0]) },
		func(q *Request) { q.Start = "2021-01-01T00:00:00+01:00" },
		func(q *Request) { q.Lon = 2.17 },
		func(q *Request) { q.District = "1" },
		func(q *Request) { q.Grain = "snapshot" },
		func(q *Request) { q.Cursor = "invalid" },
		func(q *Request) { q.Where = []Filter{{Column: "x", Equals: strings.Repeat("a", 1400)}} },
	} {
		bad := q
		edit(&bad)
		if (&run{q: bad, loc: r.loc}).validate() == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func TestJoinIntervalMultiplicity(t *testing.T) {
	q := Request{IDs: []string{strings.Repeat("b", 64)}, Grain: "month", Start: "2024-01-01T00:00:00+01:00", End: "2024-04-01T00:00:00+02:00"}
	r := testWindow(t, q)
	a := accumulator{run: r, Layer: &Layer{Grain: "day"}, cells: []*Cell{{}, {}, {}}}
	a.record(r.edges[0].AddDate(0, 0, -1), r.edges[2], nil)
	a.record(r.edges[1], r.edges[1].AddDate(0, 0, 1), nil)
	a.record(r.edges[3], r.edges[3].AddDate(0, 0, 1), nil)
	if a.Summary.Records != 2 || a.OutOfTime != 1 || a.cells[0].Records != 1 || a.cells[1].Records != 2 || a.cells[2].Records != 0 {
		t.Fatal(a)
	}
	annual := accumulator{run: r, Layer: &Layer{Grain: "year"}, coarse: true, intervals: map[int64]int{}}
	annual.record(r.edges[0], r.edges[0].AddDate(1, 0, 0), nil)
	if len(annual.Context) != 1 || annual.Context[0].End != "2025-01-01T00:00:00+01:00" || annual.Summary.Records != 1 {
		t.Fatal(annual)
	}
}

func localTable(t *testing.T, root, name, body string) string {
	t.Helper()
	a, ok := tabular.Adapter(name)
	if !ok {
		t.Fatal(name)
	}
	p := snapshot.Pin{File: name, Synthetic: true, SHA256: snapshot.Hash([]byte(body))}
	pins, err := json.Marshal(map[string]any{"access_date": "2026-12-18", "inputs": []snapshot.Pin{p}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	manifest := filepath.Join(dir, "pins.json")
	file := filepath.Join(dir, name)
	if err = os.WriteFile(manifest, pins, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := snapshot.Import(root, manifest, file, "", a)
	if err != nil {
		t.Fatal(err)
	}
	return s.ID
}

func TestJoinGaugeKeys(t *testing.T) {
	const locations = "Id_aforament,Desc_aforament,Codi_tipus_aforament,Desc_tipus_aforament,Num_carrils,Codi_districte,Codi_Barri,Codi_tipus_equip_mesura,Desc_tipus_equip_mesura,Longitud,Latitud,X_ETRS89,Y_ETRS89\n 001,test,1,t,1,1,1,1,t,2.17,41.387,0,0\n"
	const values = "Any,Id_aforament,Mes,Codi_tipus_dia,Desc_tipus_dia,Valor_IMD\n2024,001,4,1,m,12\n2024,1,4,1,m,100\n2024,001,4,2,t,Mesura no disponible\n"
	root := t.TempDir()
	series := localTable(t, root, "2024_aforament_detall_valor.csv", values)
	ref := localTable(t, root, "2024_aforament_descripcio.csv", locations)
	q := Request{IDs: []string{series, ref}, Start: "2024-04-01T00:00:00+02:00", End: "2024-05-01T00:00:00+02:00", Grain: "month", Radius: 100, Lat: 41.387, Lon: 2.17}
	out, _, err := Join(root, q)
	if err != nil {
		t.Fatal(err)
	}
	l := out.Layers[0]
	if l.NoKey != 1 || l.Summary.Records != 2 || l.Summary.Metrics["numeric_imd"] != 1 || l.Summary.Metrics["missing_imd"] != 1 || l.Summary.Ranges["valor_imd"] != (Extent{12, 12}) {
		t.Fatal(l)
	}
	q.IDs = q.IDs[:1]
	if _, _, err = Join(root, q); err == nil {
		t.Fatal("implicit context")
	}
	q.Context = true
	out, _, err = Join(root, q)
	if err != nil || out.Layers[0].Scope != "time_only" || out.Layers[0].Summary.Records != 3 {
		t.Fatal(err)
	}
	duplicate := localTable(t, root, "2024_aforament_descripcio.csv", locations+"001,other,1,t,1,1,1,1,t,2.19,41.40,0,0\n")
	q.IDs = []string{series, duplicate}
	if _, _, err = Join(root, q); err == nil {
		t.Fatal("ambiguous key after trimming")
	}
	wrong := localTable(t, root, "2025_aforament_descripcio.csv", locations)
	q.IDs = []string{series, wrong}
	if _, _, err = Join(root, q); err == nil {
		t.Fatal("wrong gauge year")
	}
}

func TestJoinMissingValues(t *testing.T) {
	var c Cell
	nativeMeasures(&c, "electricity", []string{"", "", "", "", "", ""})
	if _, ok := c.Metrics["published_value_sum"]; ok || c.Metrics["published_value_sum_missing"] != 1 {
		t.Fatal(c)
	}
	nativeMeasures(&c, "electricity", []string{"", "", "", "", "", "0"})
	if v, ok := c.Metrics["published_value_sum"]; !ok || v != 0 {
		t.Fatal(c)
	}
	if Supported(snapshot.Manifest{Parser: "native-socrata/v1", Transform: tabular.Version}) {
		t.Fatal("metadata treated as measurements")
	}
}
