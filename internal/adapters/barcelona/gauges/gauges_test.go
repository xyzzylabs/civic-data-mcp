package gauges

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const locations = "Id_aforament,Desc_aforament,Codi_tipus_aforament,Desc_tipus_aforament,Num_carrils,Codi_districte,Codi_Barri,Codi_tipus_equip_mesura,Desc_tipus_equip_mesura,Longitud,Latitud,X_ETRS89,Y_ETRS89\n" +
	" 001 ,A,2,Bicis,1,1,1,1,Espira,2.17,41.39,0,0\n" +
	"1,B,1,Trànsit,2,1,1,1,Espira,2.17,41.39,0,0\n" +
	"10-SMD-1,C,3,Rondes,2,0,0,1,Espira,2.18,41.39,0,0\n"

const values = "Any,Id_aforament,Mes,Codi_tipus_dia,Desc_tipus_dia,Valor_IMD\n" +
	"2024,1,4,2,laborables,Mesura no disponible\n" +
	"2024,001,04,1,dilluns, 0\n" +
	"2024, 001,4,2,laborables, 23\n" +
	"2024,1,4,5,diumenge,\n" +
	"2024,10-SMD-1,4,4,dissabte,45\n" +
	"2024,001,5,1,dilluns,90\n"

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T, root, inventory, profiles string) (Result, error) {
	t.Helper()
	dir := t.TempDir()
	pins := []snapshot.Pin{}
	for name, b := range map[string]string{"2024_aforament_descripcio.csv": inventory, "2024_aforament_detall_valor.csv": profiles} {
		write(t, filepath.Join(dir, name), b)
		pins = append(pins, snapshot.Pin{File: name, SHA256: snapshot.Hash([]byte(b)), Synthetic: true})
	}
	manifest := filepath.Join(dir, "inputs.json")
	data, err := json.Marshal(map[string]any{"access_date": "2026-01-01", "inputs": pins})
	if err != nil {
		t.Fatal(err)
	}
	write(t, manifest, string(data))
	return Import(context.Background(), root, manifest, dir, "2024-04")
}

func checkCode(t *testing.T, err error, want string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("expected %s, got %v", want, err)
	}
}

func TestProfileSemanticsAndReplay(t *testing.T) {
	root := t.TempDir()
	got, err := fixture(t, root, locations, values)
	if err != nil {
		t.Fatal(err)
	}
	want := Counts{Gauges: 3, Distinct: 2, ByType: map[string]int{"bicycle": 1, "traffic": 1, "ring_road": 1}, WithValues: 2, Numeric: 3, Zero: 1, Unavailable: 1, Blank: 1, Absent: 10}
	if !reflect.DeepEqual(got.Summary, want) {
		t.Fatalf("summary %+v", got.Summary)
	}
	if got.Rows[0].ID != "001" || got.Rows[1].ID != "1" || got.Rows[2].ID != "10-SMD-1" {
		t.Fatal("ID normalization")
	}
	if p := got.Rows[0].Profiles[0]; p.Status != "numeric" || p.Value == nil || *p.Value != 0 || p.Record != 2 {
		t.Fatalf("numeric zero %+v", p)
	}
	for index, status := range map[int]string{0: "absent", 1: "unavailable", 4: "blank"} {
		if p := got.Rows[1].Profiles[index]; p.Status != status || p.Value != nil {
			t.Fatalf("missing value %+v", p)
		}
	}
	page, _ := json.Marshal(got.Page)
	if got.Evidence.PageHash != snapshot.Hash(page) || got.Evidence.Profiles.Input.SHA256 != snapshot.Hash([]byte(values)) || got.Evidence.Inventory.Input.SHA256 != snapshot.Hash([]byte(locations)) {
		t.Fatal("invalid receipt")
	}
	again, err := fixture(t, root, locations, values)
	if err != nil || !reflect.DeepEqual(got, again) {
		t.Fatalf("idempotent import: %v", err)
	}
	read := func(q Request) Result {
		t.Helper()
		v, err := Read(context.Background(), root, q)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	q := got.Request
	if !reflect.DeepEqual(read(q), got) {
		t.Fatal("replay changed")
	}
	q.Month = "2024-05"
	alt := read(q)
	if alt.Summary.Numeric != 1 || *alt.Rows[0].Profiles[0].Value != 90 || alt.Evidence.QueryHash == got.Evidence.QueryHash || alt.Evidence.PageHash == got.Evidence.PageHash {
		t.Fatal("month not selected")
	}
	q.Month = "2024-06"
	if missing := read(q); missing.Summary.Absent != 15 || missing.Summary.WithValues != 0 {
		t.Fatal("absent month")
	}
	q = got.Request
	q.Day = "laborables"
	q.Lat, q.Lon, q.Radius, q.Limit = 41.39, 2.17, 1, 1
	first := read(q)
	if first.Summary.Numeric != 1 || first.Summary.Unavailable != 1 || first.Summary.Gauges != 2 || first.Next != 1 || len(first.Rows) != 1 || len(first.Rows[0].Profiles) != 1 || *first.Rows[0].Profiles[0].Value != 23 {
		t.Fatalf("first page %+v", first)
	}
	q.Offset = first.Next
	if next := read(q); next.Next != 0 || next.Rows[0].ID != "1" || !reflect.DeepEqual(next.Summary, first.Summary) {
		t.Fatal("second page")
	}
	q.Offset = 0
	q.Type = "bicycle"
	if read(q).Summary.Gauges != 1 {
		t.Fatal("type selector")
	}
	q.ID = "1"
	if none := read(q); none.Summary.Gauges != 0 || none.Rows == nil || len(none.Rows) > 0 {
		t.Fatal("empty conjunction")
	}
}

func TestRejectInvalidInputs(t *testing.T) {
	for _, tc := range []struct{ name, sites, profiles, code string }{
		{"collision", locations + strings.Split(locations, "\n")[1] + "\n", values, "ambiguous_edition"},
		{"duplicate", locations, values + "2024,001,4,1,dilluns,0\n", "ambiguous_edition"},
		{"orphan", locations, values + "2024,999,4,1,dilluns,3\n", "incompatible_sources"},
		{"geography", strings.Replace(locations, "41.39", "NaN", 1), values, "schema_changed"},
		{"type", strings.Replace(locations, "Bicis", "Rondes", 1), values, "schema_changed"},
		{"category", locations, strings.Replace(values, "dilluns", "diumenge", 1), "schema_changed"},
		{"marker", locations, strings.Replace(values, "Mesura no disponible", "unknown", 1), "schema_changed"},
		{"negative", locations, strings.Replace(values, " 23", " -1", 1), "schema_changed"},
		{"year", locations, strings.Replace(values, "2024", "2023", 1), "schema_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := fixture(t, t.TempDir(), tc.sites, tc.profiles)
			checkCode(t, err, tc.code)
		})
	}
}

func TestGuardAndDigest(t *testing.T) {
	root := t.TempDir()
	good, err := fixture(t, root, locations, values)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []func(*Request){
		func(q *Request) { q.InventoryID = "../" },
		func(q *Request) { q.Month = "2024-04-04" },
		func(q *Request) { q.Radius = 10 },
		func(q *Request) { q.Lat = 41.38; q.Lon = 2.17; q.Radius = 10001 },
		func(q *Request) { q.Offset = -1 },
		func(q *Request) { q.Limit = 21 },
		func(q *Request) { q.Day = "workday" },
		func(q *Request) { q.Type = "rail" },
	} {
		q := good.Request
		f(&q)
		_, err := Read(context.Background(), root, q)
		checkCode(t, err, "invalid_request")
	}
	q := good.Request
	q.Month = "2023-04"
	_, err = Read(context.Background(), root, q)
	checkCode(t, err, "unsupported_edition")
	q = good.Request
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Read(ctx, root, q); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation %v", err)
	}
	for _, id := range []string{q.InventoryID, q.ProfileID} {
		path := filepath.Join(root, "gauges", id, "source.csv")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		write(t, path, "!"+string(b[1:]))
		_, err = Read(context.Background(), root, q)
		checkCode(t, err, "digest_mismatch")
		write(t, path, string(b))
	}
}

func TestResponseSchema(t *testing.T) {
	got, err := fixture(t, t.TempDir(), locations, values)
	if err != nil {
		t.Fatal(err)
	}
	schema, err := jsonschema.For[Result](nil)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err = json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if err = resolved.Validate(v); err != nil {
		t.Fatal(err)
	}
}

func TestImportGuards(t *testing.T) {
	dir := t.TempDir()
	root := t.TempDir()
	path := filepath.Join(dir, "2024_aforament_descripcio.csv")
	manifest := filepath.Join(dir, "manifest.json")
	b, err := json.Marshal(map[string]any{"access_date": "2026-01-01", "inputs": []snapshot.Pin{{File: filepath.Base(path), SHA256: snapshot.Hash([]byte(locations)), Synthetic: true}}})
	if err != nil {
		t.Fatal(err)
	}
	write(t, manifest, string(b))
	check := func(month, code string) {
		t.Helper()
		_, err := Import(context.Background(), root, manifest, dir, month)
		checkCode(t, err, code)
	}
	check("2024", "invalid_request")
	check("2034-01", "unsupported_edition")
	check("2024-04", "missing_file")
	write(t, path, "!"+locations[1:])
	check("2024-04", "digest_mismatch")
	if err := os.Truncate(path, maxInventoryBytes+1); err != nil {
		t.Fatal(err)
	}
	check("2024-04", "budget_exceeded")
}
