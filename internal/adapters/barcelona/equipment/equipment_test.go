package equipment

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func checkCode(t *testing.T, err error, want string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("want %s, got %v", want, err)
	}
}

func TestDescribe(t *testing.T) {
	const distribution = "01234567-abcd-efab-cdef-012345678901"
	const u = "https://opendata-ajuntament.barcelona.cat/data/dataset/" + catalog.EquipmentID + "/resource/" + distribution + "/download"
	const catalogue = "https://datos.gob.es/es/catalogo/fake"
	p := snapshot.Pin{File: Filename, URL: u + "?token=redact#private", Catalogue: catalogue + "?secret"}
	m, err := describe(p, time.Time{})
	if err != nil || m.Input.URL != u || m.Input.Catalogue != catalogue || m.Transform != Version || m.DistributionID != distribution {
		t.Fatalf("register metadata: %+v %v", m, err)
	}
	for _, bad := range []snapshot.Pin{
		{File: Filename, URL: "https://example.org"},
		{File: Filename, URL: strings.Replace(u, catalog.EquipmentID, catalog.NoiseID, 1)},
		{File: "other.csv", URL: u},
	} {
		_, err = describe(bad, time.Time{})
		checkCode(t, err, "unsupported_edition")
	}
	p.Catalogue = "https://example.org/es/catalogo/fake"
	_, err = describe(p, time.Time{})
	checkCode(t, err, "invalid_manifest")
	p.Synthetic = true
	m, err = describe(p, time.Time{})
	if err != nil || m.Input.URL != "" || m.Input.Catalogue != "" || m.DatasetID == catalog.EquipmentID {
		t.Fatalf("synthetic metadata: %+v %v", m, err)
	}
}

func row(id, lat, from, to string) string {
	return fmt.Sprintf("%s,01,C,Street,1,1,\"Quarter, A\",1,District,%s,2.1,%s,%s,Traffic\r\n", id, lat, from, to)
}

func parse(t *testing.T, csv, access string) (snapshot.Manifest, *Index, error) {
	t.Helper()
	month := "2024-10"
	start, end, err := snapshot.Month(month, Adapter.Zone)
	if err != nil {
		t.Fatal(err)
	}
	m := snapshot.Manifest{Transform: Version, Timezone: Adapter.Zone, DeclaredMonth: month, AccessDate: access, Excluded: &snapshot.Excluded{}}
	idx, err := scan(strings.NewReader(csv), &m, start, end)
	return m, idx, err
}

func TestValidDates(t *testing.T) {
	one := row("A", "41.2", "2024-10-25", "2024-10-27")
	rows := row("A", "41.3", "2024-10-29", "") + one + one +
		row("B", "41.4", "2024-10-01", "2024-10-01") +
		row("C", "41.4", "2024-02-29", "2024-09-30") +
		row("D", "41.4", "2024-11-01", "") +
		row("", "41.4", "2024-10-01", "")
	for _, bad := range []string{"4_1.2", "0x1.4cp+5", "NaN", "Inf", "2.1", "", "42.1"} {
		rows += row("E", bad, "2024-10-01", "")
	}
	quoted := "\ufeff\"" + strings.ReplaceAll(Header, ",", "\",\"") + "\"\r\n"
	m, idx, err := parse(t, quoted+rows, "2024-10-30")
	if err != nil {
		t.Fatal(err)
	}
	if m.Clock.Total != 14 || m.Counts.Rows != 4 || m.Counts.DuplicateRows != 1 || *m.Excluded != (snapshot.Excluded{Unkeyed: 1, OutsideMonth: 2, InvalidCoordinates: 7}) {
		t.Fatalf("unexpected diagnostics: %+v %+v", m, *m.Excluded)
	}
	b, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	idx, err = Decode(m, b)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, at   string
		lat      float64
		boundary bool
	}{
		{"A", "2024-10-24T21:59:59Z", 0, false},
		{"A", "2024-10-24T22:00:00Z", 41.2, true},
		{"A", "2024-10-26T14:00:00Z", 41.2, false},
		// Both instances of local 02:00 fall on the same removal day.
		{"A", "2024-10-27T00:00:00Z", 41.2, true},
		{"A", "2024-10-27T01:00:00Z", 41.2, true},
		{"A", "2024-10-27T22:59:59Z", 41.2, true},
		{"A", "2024-10-27T23:00:00Z", 0, false},
		{"A", "2024-10-28T23:00:00Z", 41.3, true},
		{"A", "2024-10-30T22:59:59Z", 41.3, false},
		{"A", "2024-10-30T23:00:00Z", 0, false},
		{"B", "2024-09-30T22:00:00Z", 41.4, true},
		{"B", "2024-10-01T22:00:00Z", 0, false},
		{"absent", "2024-10-26T12:00:00Z", 0, false},
	} {
		at, err := time.Parse(time.RFC3339, tc.at)
		if err != nil {
			t.Fatal(err)
		}
		p, ok := idx.At(tc.id, at)
		if ok != (tc.lat != 0) || p.Lat != tc.lat || (ok && p.Lon != 2.1) || p.Boundary != tc.boundary {
			t.Fatalf("lookup %+v: %+v %v", tc, p, ok)
		}
	}
	_, err = Decode(m, []byte(strings.Replace(string(b), "41.2", "0", 1)))
	checkCode(t, err, "schema_changed")
	m.Transform = snapshot.Transform
	_, err = Decode(m, b)
	checkCode(t, err, "unsupported_edition")
}

func TestRejectInvalidRegisters(t *testing.T) {
	const header = Header + "\n"
	good := row("1", "41.2", "2024-10-01", "2024-10-09")
	for _, tc := range []struct{ csv, code string }{
		{"", "schema_changed"},
		{header, "outside_coverage"},
		{"<html>Error</html>\n", "schema_changed"},
		{header + good + "\"broken\n", "schema_changed"},
		{header + strings.Replace(good, "Street", "\x00", 1), "schema_changed"},
		{header + "\xff\n", "schema_changed"},
		{header + "too,few,columns\n", "schema_changed"},
		{header + row("A", "41.2", "", ""), "schema_changed"},
		{header + row("A", "41.2", "2024-02-30", ""), "schema_changed"},
		{header + row("A", "41.2", "2024-10-02", "2024-10-01"), "schema_changed"},
		{header + row("A", "41.2", "2024-11-01", ""), "outside_coverage"},
		{header + good + row("1", "41.3", "2024-10-09", ""), "ambiguous_edition"},
		{header + good + row("1", "41.3", "2024-10-01", "2024-10-09"), "ambiguous_edition"},
		{header + strings.Repeat("x", 16<<10), "unsupported_format"},
		{header + strings.Repeat(good, maxRows+1), "budget_exceeded"},
	} {
		_, _, err := parse(t, tc.csv, "2024-12-01")
		checkCode(t, err, tc.code)
	}
	_, _, err := parse(t, header+good, "2024-09-30")
	checkCode(t, err, "outside_coverage")
}
