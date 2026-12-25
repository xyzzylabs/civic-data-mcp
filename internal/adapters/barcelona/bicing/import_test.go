package bicing

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func march(t *testing.T) (time.Time, time.Time) {
	t.Helper()
	start, end, err := snapshot.Month("2024-03", Profile.Zone)
	if err != nil {
		t.Fatal(err)
	}
	return start, end
}

func checkCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}

func TestDescribe(t *testing.T) {
	start, _ := march(t)
	const stem = "2024_03_Marc_BicingNou_"
	const base = "https://opendata-ajuntament.barcelona.cat/data/dataset/"
	const suffix = "/resource/01234567-abcd-efab-cdef-012345678901/download"
	for _, tc := range []struct{ name, id, version string }{
		{"ESTACIONS", catalog.BicingStatusID, StatusVersion},
		{"INFORMACIO", catalog.BicingInfoID, LocationVersion},
	} {
		u := base + tc.id + suffix
		p := snapshot.Pin{File: stem + tc.name + ".7z", URL: u + "?key=redact#private", Catalogue: "https://datos.gob.es/es/catalogo/test?private"}
		m, err := describe(p, start)
		if err != nil || m.Transform != tc.version || m.Input.URL != u || m.Input.Catalogue != "https://datos.gob.es/es/catalogo/test" || m.Member != stem+tc.name+".csv" {
			t.Fatalf("bad profile: %+v %v", m, err)
		}
		for _, bad := range []snapshot.Pin{
			{File: strings.Replace(p.File, "2024", "2023", 1), URL: u},
			{File: p.File, URL: base + catalog.NoiseID + suffix},
			{File: p.File, URL: "https://example.org"},
			{File: "../" + p.File, URL: u},
		} {
			_, err = describe(bad, start)
			checkCode(t, err, "unsupported_edition")
		}
		p.Catalogue = "https://example.org/es/catalogo/test"
		_, err = describe(p, start)
		checkCode(t, err, "invalid_manifest")
	}
}

func readCSV(t *testing.T, header, rows string) (snapshot.Manifest, any, error) {
	t.Helper()
	start, end := march(t)
	m := snapshot.Manifest{Transform: StatusVersion, Columns: statusColumns, Excluded: &snapshot.Excluded{}, DeclaredMonth: "2024-03", Timezone: Profile.Zone}
	if header == infoColumns {
		m.Transform, m.Columns = LocationVersion, infoColumns
	}
	quoted := "\ufeff\"" + strings.ReplaceAll(header, ",", "\",\"") + "\"\r\n"
	v, err := scan(strings.NewReader(quoted+rows), &m, start, end)
	return m, v, err
}

func statusRow(id, reported, state, bikes, docks string, updated int64) string {
	return fmt.Sprintf("%s,%s,1,1,%s,%s,TRUE,%q,1,1,1,NA,%d,0,NA\n", id, bikes, docks, reported, state, updated)
}

func infoRow(id, lat string, updated int64) string {
	return fmt.Sprintf("%s,\"Moll, 3\",STATION,%s,2.1,NA,\"Carrer, 3\",NA,NA,10,TRUE,1,1000,TRUE,NA,NA,%d,0,NA\n", id, lat, updated)
}

func TestStatusQualityAndBoundaries(t *testing.T) {
	start, end := march(t)
	ts := start.Unix()
	epoch := func(offset int64) string { return strconv.FormatInt(ts+offset, 10) }
	row := func(offset int64) string { return statusRow("3", epoch(0), "IN_SERVICE", "2", "5", ts+offset) }
	rows := row(901) + row(900) + row(0) + row(0) +
		statusRow("1", "NA", "IN_SERVICE", "NA", "NA", ts) +
		statusRow("2", epoch(1), "IN_SERVICE", "0", "0", ts) +
		statusRow("4", epoch(0), "MAINTENANCE", "2", "5", ts) +
		statusRow("NA", "NA", "NA", "NA", "NA", ts) + row(-1) + row(end.Unix()-ts)
	m, data, err := readCSV(t, statusColumns, rows)
	if err != nil {
		t.Fatal(err)
	}
	if m.Clock.Total != 10 || m.Counts.Rows != 7 || m.Counts.DuplicateRows != 1 || m.Excluded.Unkeyed != 1 || m.Excluded.OutsideMonth != 2 || m.ObservedFirstUTC != start.UTC().Format(time.RFC3339) || m.ObservedLastUTC != start.Add(901*time.Second).UTC().Format(time.RFC3339) {
		t.Fatalf("unexpected diagnostics %+v %+v", m, *m.Excluded)
	}
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := DecodeStatus(m, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Hours) != 743 || !slices.Equal(s.Hours[0].IDs, []string{"1", "2", "3", "4"}) || s.Fresh[0].Counts.Rows != 3 || !slices.Equal(s.Fresh[0].IDs, []string{"3"}) {
		t.Fatal("incorrect hour or freshness counts")
	}
	want := Quality{OutOfService: 1, MissingReported: 1, Future: 1, Stale: 1, MissingBikes: 1, MissingDocks: 1, ZeroBikes: 1, Mismatch: 1}
	if s.Quality[0] != want {
		t.Fatalf("quality: %+v", s.Quality[0])
	}
	for _, tc := range []struct {
		id              string
		offset, updated int64
		bikes           int16
		fresh           bool
	}{
		{"3", 899, 0, 2, true}, {"3", 900, 900, 2, true}, {"3", 901, 901, 2, false}, {"1", 0, 0, -1, false}, {"2", 0, 0, 0, false},
	} {
		v, e := s.Latest(tc.id, ts+tc.offset)
		if e != nil || v == nil || int64(v.Updated) != ts+tc.updated || v.Fresh() != tc.fresh || v.Bikes != tc.bikes {
			t.Fatalf("lookup %+v: %+v %v", tc, v, e)
		}
	}
	if v, err := s.Latest("3", ts-1); err != nil || v != nil {
		t.Fatal("looked ahead")
	}
}

func TestLocationHistory(t *testing.T) {
	for _, bad := range []string{"4_1.30", "0x1.4cp+5"} {
		if coordinate([]string{"", "", "", bad, "2.15"}, 1).valid() {
			t.Fatalf("invalid latitude accepted: %s", bad)
		}
	}
	start, _ := march(t)
	ts := start.Unix()
	same := func(offset int64) string { return infoRow("7", "41.30", ts+offset) }
	rows := infoRow("7", "41.31", ts+2400) + same(1200) + same(0) + same(0) + same(300) +
		infoRow("2", "41.30", ts+600) + infoRow("7", "NaN", ts+900) + infoRow("2", "43.0", ts+900) + same(2200)
	m, data, err := readCSV(t, infoColumns, rows)
	if err != nil {
		t.Fatal(err)
	}
	if m.Excluded.InvalidCoordinates != 2 || m.Counts.Rows != 7 || m.Counts.DuplicateRows != 1 {
		t.Fatalf("positions %+v %+v", m.Counts, *m.Excluded)
	}
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	l, err := DecodeLocations(m, b)
	if err != nil {
		t.Fatal(err)
	}
	runs := l.Stations["7"]
	if len(runs) != 4 || runs[0].Last != 1 || runs[0].Distance(runs[3]) <= 25 {
		t.Fatalf("runs %+v", runs)
	}
	for _, off := range []int64{-1, 600, 900, 2101, 3301} {
		if _, _, ok := l.At("7", ts+off); ok {
			t.Fatalf("unexpected location at %d", off)
		}
	}
	for _, tc := range []struct {
		offset, tick int64
		lat          float64
	}{{0, 0, 41.30}, {599, 300, 41.30}, {2100, 1200, 41.30}, {2399, 2200, 41.30}, {2400, 2400, 41.31}, {3300, 2400, 41.31}} {
		r, at, ok := l.At("7", ts+tc.offset)
		if !ok || at != ts+tc.tick || r.Lat != tc.lat {
			t.Fatalf("at %d: %+v %d %v", tc.offset, r, at, ok)
		}
	}
}

func TestInvalidCSV(t *testing.T) {
	start, end := march(t)
	ts := start.Unix()
	valid := statusRow("3", "NA", "IN_SERVICE", "2", "5", ts)
	for _, tc := range []struct{ header, rows, code string }{
		{strings.Replace(statusColumns, "station_id", "other", 1), valid, "schema_changed"},
		{statusColumns, valid + "too,few\n", "schema_changed"},
		{statusColumns, valid + "\xff", "schema_changed"},
		{statusColumns, statusRow("03", "NA", "IN_SERVICE", "2", "5", ts), "schema_changed"},
		{statusColumns, statusRow("3", "bad", "IN_SERVICE", "2", "5", ts), "schema_changed"},
		{statusColumns, statusRow("3", "NA", "OPEN", "2", "5", ts), "schema_changed"},
		{statusColumns, statusRow("3", "NA", "IN_SERVICE", "-1", "5", ts), "schema_changed"},
		{statusColumns, statusRow("3", "NA", "IN_SERVICE", "2", "5", ts*1000), "schema_changed"},
		{statusColumns, statusRow("3", "NA", "IN_SERVICE", "2", "5", end.Unix()), "outside_coverage"},
		{statusColumns, valid + statusRow("3", "NA", "IN_SERVICE", "4", "5", ts), "ambiguous_edition"},
		{infoColumns, infoRow("3", "41.1", ts) + infoRow("3", "41.2", ts), "ambiguous_edition"},
	} {
		_, _, err := readCSV(t, tc.header, tc.rows)
		checkCode(t, err, tc.code)
	}
}
