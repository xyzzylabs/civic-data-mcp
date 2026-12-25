package tabular

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const roadFile = "2024_04_Abril_TRAMS_TRAMS.csv"
const roadCSV = "idTram,data,estatActual,estatPrevist\n001,20240401000000,0,1\n002,20240430235959,6,0\n"

func tableError(t *testing.T, err error, want string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("expected %s, got %v", want, err)
	}
}

func TestNativeProfiles(t *testing.T) {
	if _, ok := Adapter("unlisted.csv"); ok {
		t.Fatal("unregistered adapter")
	}
	for name, e := range editions {
		a, ok := Adapter(name)
		if !ok || a.WholeFile != (e.month == "") || a.Zone != "Europe/Madrid" {
			t.Fatalf("bad profile for %s", name)
		}
		p := snapshot.Pin{File: name, URL: e.url, Catalogue: e.catalogue}
		var start time.Time
		if e.month != "" {
			var err error
			start, _, err = snapshot.Month(e.month, a.Zone)
			if err != nil {
				t.Fatal(err)
			}
			_, err = a.Describe(p, start.AddDate(0, 1, 0))
			tableError(t, err, "unsupported_edition")
		}
		m, err := a.Describe(p, start)
		if err != nil || m.DatasetID != e.id || m.Input != p || m.Measurement == "" || m.Publisher == "" || m.DistributionID == "" || m.Transform != Version {
			t.Fatalf("%s: incomplete source description %+v %v", name, m, err)
		}
		for _, edit := range []func(*snapshot.Pin){
			func(p *snapshot.Pin) { p.URL += "?token=untrusted" },
			func(p *snapshot.Pin) { p.Catalogue = "https://invalid.example/other" },
			func(p *snapshot.Pin) { p.File = "wrong.csv" },
		} {
			other := p
			edit(&other)
			_, err = a.Describe(other, start)
			tableError(t, err, "unsupported_edition")
		}
	}
}

// Build a pinned local file in a directory separate from the store.
func tableFixture(t *testing.T, name string, body []byte, adapter snapshot.Adapter) (string, func(string) (snapshot.Snapshot, error)) {
	t.Helper()
	dir, root := t.TempDir(), t.TempDir()
	pin := snapshot.Pin{File: name, SHA256: snapshot.Hash(body), Synthetic: true, URL: "https://invalid.example/test", Catalogue: "fixture"}
	doc, err := json.Marshal(map[string]any{"access_date": "2026-12-18", "inputs": []snapshot.Pin{pin}})
	if err != nil {
		t.Fatal(err)
	}
	file, pins := filepath.Join(dir, name), filepath.Join(dir, "inputs.json")
	for path, b := range map[string][]byte{file: body, pins: doc} {
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root, func(month string) (snapshot.Snapshot, error) {
		return snapshot.Import(root, pins, file, month, adapter)
	}
}

func TestNativeSnapshotReplay(t *testing.T) {
	a, _ := Adapter(roadFile)
	root, load := tableFixture(t, roadFile, []byte(roadCSV), a)
	for _, month := range []string{"", "2024-05", "2025-04"} {
		_, err := load(month)
		tableError(t, err, "unsupported_edition")
	}
	s, err := load("2024-04")
	if err != nil {
		t.Fatal(err)
	}
	again, err := load("2024-04")
	if err != nil || again.ID != s.ID {
		t.Fatal("unstable snapshot", again.ID, err)
	}
	m, index, raw, err := snapshot.LoadSource(root, s.ID)
	if err != nil || string(raw) != roadCSV || m.Input.URL != "" || m.Input.Catalogue != "" || m.Counts.Rows != 2 || m.Clock.Total != 2 || m.DeclaredMonth != "2024-04" || m.Timezone != "" || m.ObservedFirstUTC != "" || m.ObservedLastUTC != "" {
		t.Fatal("bad source or invented UTC times", m, err)
	}
	cols, err := Columns(m, index)
	if err != nil || strings.Join(cols, ",") != "idTram,data,estatActual,estatPrevist" {
		t.Fatal(cols, err)
	}
	var rows [][]string
	idx, err := Visit(m, index, raw, func(row []string) error { rows = append(rows, slices.Clone(row)); return nil })
	if err != nil || idx.Rows != 2 || len(rows) != 2 || rows[0][0] != "001" || rows[0][2] != "0" || rows[1][2] != "6" || !slices.Equal(idx.Empty, []int{0, 0, 0, 0}) {
		t.Fatal(rows, idx, err)
	}
	stop := errors.New("visitor stopped")
	_, err = Visit(m, index, raw, func([]string) error { return stop })
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	_, err = Visit(m, index, bytes.SplitAfterN(raw, []byte("0,1\n"), 2)[0], nil)
	tableError(t, err, "schema_changed")
	_, err = Decode(m, []byte("{}"))
	tableError(t, err, "schema_changed")
	foreign := m
	foreign.Transform = "other"
	_, err = Columns(foreign, index)
	tableError(t, err, "unsupported_edition")
	// Same-length changes evade a size-only check. No bytes should escape.
	for _, file := range []string{"source.csv", "index.json", "manifest.json"} {
		path := filepath.Join(root, s.ID, file)
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		changed := bytes.Clone(original)
		changed[len(changed)/2] ^= 1
		if err = os.WriteFile(path, changed, 0600); err != nil {
			t.Fatal(err)
		}
		_, idx, raw, err := snapshot.LoadSource(root, s.ID)
		tableError(t, err, "digest_mismatch")
		if len(idx) != 0 || len(raw) != 0 {
			t.Fatal("unverified data returned", file)
		}
		if err = os.WriteFile(path, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNativeCSVValidation(t *testing.T) {
	m := snapshot.Manifest{Input: snapshot.Pin{File: roadFile}}
	for _, bad := range []string{
		strings.Replace(roadCSV, "estatActual", "actual", 1),
		strings.Replace(roadCSV, "0,1\n", "0\n", 1),
		strings.Replace(roadCSV, "6,0\n", "6,0,0\n", 1),
		roadCSV + "3,20240402001010,2,\"truncated",
		strings.Replace(roadCSV, "20240401000000", "20240331235959", 1),
		strings.Replace(roadCSV, "20240430235959", "20240501000000", 1),
		strings.Replace(roadCSV, "20240401000000", "20240431000000", 1),
		strings.Replace(roadCSV, "20240401000000", "20240401", 1),
		strings.Replace(roadCSV, "0,1\n", "1.5,1\n", 1),
	} {
		_, err := scan(m, []byte(bad), nil)
		tableError(t, err, "schema_changed")
	}
	_, err := scan(m, []byte(headers["traffic"]), nil)
	tableError(t, err, "outside_coverage")
	idx, err := scan(m, []byte("\ufeff"+roadCSV), nil)
	if err != nil || idx.Rows != 2 {
		t.Fatal(idx, err)
	}
	for _, suffix := range []string{"\xff", "\x00"} {
		_, err = scan(m, []byte(roadCSV+suffix), nil)
		tableError(t, err, "unsupported_format")
	}
	m.Input.File = "transit_relacio_trams.csv"
	_, err = scan(m, []byte(headers["road-map"]+"\n1,ok,"+strings.Repeat("x", (384<<10)+1)), nil)
	tableError(t, err, "budget_exceeded")
	m.Bytes = maxBytes + 1
	_, err = read(nil, &m, time.Time{}, time.Time{})
	tableError(t, err, "budget_exceeded")
}

func TestNativeWholeFile(t *testing.T) {
	const name = "2024_aforament_detall_valor.csv"
	a, _ := Adapter(name)
	root, load := tableFixture(t, name, []byte("Any,Id_aforament,Mes,Codi_tipus_dia,Desc_tipus_dia,Valor_IMD\n2024, 010 ,01,3,\"alpha, beta\",0\n2024, 010 ,12,4,other,\n"), a)
	_, err := load("2024-04")
	tableError(t, err, "unsupported_edition")
	s, err := load("")
	if err != nil {
		t.Fatal(err)
	}
	m, index, raw, err := snapshot.LoadSource(root, s.ID)
	if err != nil || m.DeclaredMonth != "" {
		t.Fatal(m, err)
	}
	idx, err := Visit(m, index, raw, func(row []string) error {
		if row[1] != " 010 " || row[2] == "01" && (row[4] != "alpha, beta" || row[5] != "0") {
			t.Fatal(row)
		}
		return nil
	})
	if err != nil || idx.Year != "2024" || idx.Rows != 2 || idx.Empty[5] != 1 {
		t.Fatal(idx, err)
	}
}

func TestNativeDateFields(t *testing.T) {
	// Native time fields and the travel reader’s optional trailing values.
	for _, tc := range []struct{ name, good, bad string }{
		{"2024_04_Abril_ITINERARIS_ITINERARIS.csv", "1,0,20240401120000,0,0,0,,", "1,0,20240401240000,0,0,0,0,0"},
		{"2025_04_Abril_ITINERARIS_ITINERARIS.csv", "1,0,20250401120000,0,0,0,1,1", "1,0,20250401120000,0,0,,1,1"},
		{"2024_04_Abril_qualitat_aire_BCN.csv", "08,Test,01,Test,1,2,2024,04,30" + strings.Repeat(",0,V", 24), "08,Test,01,Test,1,2,2024,04,31" + strings.Repeat(",0,V", 24)},
		{"2024_aforament_detall_valor.csv", "2024,id,1,a,b,0", "2024,id,13,a,b,0"},
		{"2024_consum_electricitat_bcn.csv", "2024,2024-02-29,08001,A,1,0", "2024,2023-02-28,08001,A,1,0"},
		{"2024_incidents_gestionats_gub.csv", "1,A,02,B,3,C,2024,1,D,1", "1,A,02,B,3,C,2024,0,D,1"},
		{"trafic_vaixells_2024.csv", "2024,202412,12,A,1,B,1,1,2", "2024,202312,12,A,1,B,1,1,2"},
		{"2024_festes-assistentsmerce.csv", "A,2024,1,B", "A,2025,1,B"},
		{"2024_festes-festesciutat-order-name.csv", "a,b,c,d,e,f,g,h,i,j,k,2024", "a,b,c,d,e,f,g,h,i,j,k,2023"},
		{"2024_grec_dades.csv", "2024,A,B,1,C", "2023,A,B,1,C"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := snapshot.Manifest{Input: snapshot.Pin{File: tc.name}}
			header := headers[editions[tc.name].kind] + "\n"
			if _, err := scan(m, []byte(header+tc.good), nil); err != nil {
				t.Fatal(err)
			}
			_, err := scan(m, []byte(header+tc.bad), nil)
			tableError(t, err, "schema_changed")
		})
	}
}

func TestNativeAgenda(t *testing.T) {
	const name = "opendatabcn_agenda-cultural-csv.csv"
	encode := func(s string) []byte {
		b := []byte{0xff, 0xfe}
		for _, u := range utf16.Encode([]rune(s)) {
			b = binary.LittleEndian.AppendUint16(b, u)
		}
		return b
	}
	fields := make([]string, 40)
	fields[0], fields[1], fields[24], fields[37] = "002", "Festa 🎵", "private field", "2026-01-01"
	text := headers["agenda"] + "\r\n" + strings.Join(fields, ",") + "\r\n"
	a, _ := Adapter(name)
	root, load := tableFixture(t, name, encode(text), a)
	s, err := load("")
	if err != nil {
		t.Fatal(err)
	}
	m, index, raw, err := snapshot.LoadSource(root, s.ID)
	if err != nil || m.Encoding != "UTF-16LE" || strings.Contains(m.Columns, "values_value") || bytes.Contains(index, []byte("private field")) {
		t.Fatal(m, err)
	}
	idx, err := Visit(m, index, raw, func(row []string) error {
		if len(row) != 12 || row[1] != "Festa 🎵" || row[9] != "2026-01-01" || slices.Contains(row, "private field") {
			t.Fatal(row)
		}
		return nil
	})
	if err != nil || idx.Rows != 1 || idx.Empty[9] != 0 {
		t.Fatal(idx, err)
	}
	for _, bad := range [][]byte{[]byte(text), {0xff, 0xfe, 1}, {0xfe, 0xff}, {0xff, 0xfe, 0, 0xd8}, {0xff, 0xfe, 0, 0xd8, 'a', 0}, encode(text + "\x00")} {
		_, err := scan(m, bad, nil)
		tableError(t, err, "unsupported_format")
	}
	_, err = scan(m, encode(strings.TrimSpace(text)+",extra"), nil)
	tableError(t, err, "schema_changed")
}

func TestNativeJSONRecords(t *testing.T) {
	const name = "stations.json"
	m := snapshot.Manifest{Input: snapshot.Pin{File: name}}
	body := `[{"latitud":"41.30","nom_estacio":null,"codi_estacio":"01"},{"codi_estacio":"02","nom_estacio":"test"}]`
	idx, err := scan(m, []byte(body), nil)
	if err != nil || !slices.Equal(idx.Empty, []int{0, 1, 1, 2, 2}) || idx.Rows != 2 {
		t.Fatal(idx, err)
	}
	for _, bad := range []string{
		`{}`, body + ` {}`, body[:len(body)-1], `[{"codi_estacio":"01","codi_estacio":"02"}]`,
		`[{"codi_estacio":"01","extra":"unknown"}]`, `[{"codi_estacio":[]}]`, `[{"codi_estacio":1}]`, `[{"nom_estacio":"no code"}]`,
	} {
		_, err := scan(m, []byte(bad), nil)
		tableError(t, err, "schema_changed")
	}
	for _, tc := range []struct{ name, good, bad string }{
		{"local.json", `[{"any_calendari":"2024","data":"2024-02-29T00:00:00.000"}]`, `2024-02-31T00:00:00.000`},
		{"region.json", `[{"any_calendari":"2024","data":"2024-02-29T00:00:00.000"}]`, `2024-bad`},
		{"culture_locations.json", `[{"codi":"A","data_inici":"2025-04-30T23:59:59.000"}]`, "2025-05-01T00:00:00.000"},
		{"culture_2024_design.json", `[{"codi":"A","data_inici":"2024-01-01T00:00:00.000"}]`, "2023-12-31T23:59:59.000"},
		{"air.json", `[{"codi_eoi":"01","magnitud":"5","rows_count":"0"}]`, "-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.Input.File = tc.name
			if _, err := scan(m, []byte(tc.good), nil); err != nil {
				t.Fatal(err)
			}
			cut := strings.LastIndex(tc.good, `:"`) + 2
			_, err = scan(m, []byte(tc.good[:cut]+tc.bad+`"}]`), nil)
			tableError(t, err, "schema_changed")
		})
	}
}

func TestNativeMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, template, columns string
		row                     []string
	}{
		{"traffic554.json", `{"success":true,"result":{"id":"@id","resources":[{"id":"a","name":"traffic","url":"not returned","format":"CSV","created":"2024","last_modified":null}],"extras":[]}}`, "id,name,format,created,last_modified", []string{"a", "traffic", "CSV", "2024", ""}},
		{"nzvn-apee_meta.json", `{"id":"@id","owner":{"name":"not returned"},"columns":[{"fieldName":"t","name":"time","dataTypeName":"text","description":"time code"}]}`, "fieldName,name,dataTypeName,description", []string{"t", "time", "text", "time code"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := snapshot.Manifest{Input: snapshot.Pin{File: tc.name}}
			body := strings.Replace(tc.template, "@id", editions[tc.name].id, 1)
			idx, err := scan(m, []byte(body), func(r []string) error {
				if !slices.Equal(tc.row, r) {
					t.Fatal(r)
				}
				return nil
			})
			if err != nil || idx.Rows != 1 || strings.Join(idx.Columns, ",") != tc.columns {
				t.Fatal(idx, err)
			}
			for _, bad := range []string{
				tc.template,
				strings.Replace(body, `"id":`, `"ID":"wrong","id":`, 1),
				body + "[]",
				body[:len(body)-1],
				strings.Replace(body, "{", `{"extra":`+strings.Repeat("[", 44)+"1"+strings.Repeat("]", 44)+",", 1),
				strings.Replace(body, `"id":`, `"id":"wrong","id":`, 1), strings.Replace(body, `"name":`, `"name":false,"name":`, 1),
				strings.NewReplacer(`"name":"traffic"`, `"name":""`, `"fieldName":"t"`, `"fieldName":""`).Replace(body),
			} {
				_, err := scan(m, []byte(bad), nil)
				tableError(t, err, "schema_changed")
			}
			if idx.Kind == "ckan" {
				_, err = scan(m, []byte(strings.Replace(body, "true", "false", 1)), nil)
				tableError(t, err, "schema_changed")
			}
		})
	}
}

func TestNativeXEMAProjection(t *testing.T) {
	const body = `[{"codi_estacio":"D5","codi_variable":"35","data_lectura":"2024-04-02T00:00:00.000","valor_lectura":"0","codi_base":"SH"}]`
	root, load := tableFixture(t, "weather.json", []byte(body), weather.Adapter)
	s, err := load("2024-04")
	if err != nil {
		t.Fatal(err)
	}
	m, index, raw, err := snapshot.LoadSource(root, s.ID)
	if err != nil || m.Counts.Rows != 0 || m.Excluded.MissingFlag != 1 {
		t.Fatal(m, err)
	}
	columns, err := Columns(m, index)
	if err != nil || len(columns) != 6 {
		t.Fatal(columns, err)
	}
	idx, err := Visit(m, index, raw, func(row []string) error {
		if row[slices.Index(columns, "valor_lectura")] != "0" || row[slices.Index(columns, "codi_estat")] != "" {
			t.Fatal(row)
		}
		return nil
	})
	if err != nil || idx.Rows != 1 || !slices.Equal(idx.Columns, columns) || idx.Empty[4] != 1 {
		t.Fatal(idx, err)
	}
	_, err = Visit(m, []byte("{}"), raw, nil)
	tableError(t, err, "schema_changed")
}
