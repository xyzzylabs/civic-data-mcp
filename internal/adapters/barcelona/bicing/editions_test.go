package bicing

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestLegacyStationInformation(t *testing.T) {
	start, end := march(t)
	withHeader := func(header, rows string) (snapshot.Manifest, any, error) {
		m := snapshot.Manifest{Transform: LocationVersion, Columns: infoColumns, Excluded: &snapshot.Excluded{}}
		v, err := scan(strings.NewReader(header+"\n"+rows), &m, start, end)
		return m, v, err
	}
	// The modern update field would read the old is_valet_station column.
	old := fmt.Sprintf("17,\"Moll, 3\",STATION,41.35,2.1,NA,test,8013,21,TRUE,1000,TRUE,NA,\"\",%d,1,NA,NA,NA,NA\n", start.Unix())
	m, data, err := withHeader(legacyInfoColumns, old)
	if err != nil || m.Columns != legacyInfoColumns || m.Parser != extendedParser || m.Counts.Rows != 1 {
		t.Fatalf("legacy import: %+v %v", m, err)
	}
	p, at, ok := data.(*Locations).At("17", start.Unix())
	if !ok || at != start.Unix() || p.Lat != 41.35 || p.Lon != 2.1 {
		t.Fatal(p, at, ok)
	}
	for _, tc := range []struct{ header, rows string }{
		{legacyInfoColumns, infoRow("17", "41.35", start.Unix())},
		{infoColumns, old},
		{strings.Replace(legacyInfoColumns, "lat,lon", "lon,lat", 1), old},
		{strings.Replace(legacyInfoColumns, "name,physical_configuration", "\"name,physical_configuration\"", 1), old},
	} {
		_, _, err := withHeader(tc.header, tc.rows)
		checkCode(t, err, "schema_changed")
	}
}

func TestHistoricalStatusAndAvailability(t *testing.T) {
	start, _ := march(t)
	ts := start.Unix()
	report := strconv.FormatInt(ts, 10)
	rows := statusRow("1", report, "PLANNED", "2", "10", ts) +
		statusRow("2", report, "NOT_IN_SERVICE", "2", "10", ts) +
		fmt.Sprintf("3,-1,1,-2,10,%d,TRUE,IN_SERVICE,1,1,1,NA,%d,1,NA\n", ts, ts) +
		fmt.Sprintf("4,6,7,-1,10,%d,TRUE,IN_SERVICE,1,1,1,NA,%d,1,NA\n", ts, ts) +
		statusRow("5", report, "IN_SERVICE", "NA", "5", ts) +
		statusRow("6", report, "IN_SERVICE", "0", "5", ts)
	m, data, err := readCSV(t, statusColumns, rows)
	if err != nil || m.Parser != extendedParser || m.Counts.Rows != 6 {
		t.Fatal(m, err)
	}
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	status, err := DecodeStatus(m, b)
	if err != nil {
		t.Fatal(err)
	}
	var q Quality
	for _, hour := range status.Quality {
		q.Add(hour)
	}
	if q.OutOfService != 2 || q.NegativeBikes != 1 || q.NegativeBikeType != 2 || q.MissingBikes != 2 || q.ZeroBikes != 1 || status.Fresh[0].Counts.Rows != 4 {
		t.Fatal(q, status.Fresh[0])
	}
	for _, tc := range []struct {
		id, state string
		bikes     int16
		fresh     bool
	}{
		{"1", "PLANNED", 2, false}, {"2", "NOT_IN_SERVICE", 2, false},
		{"3", "IN_SERVICE", -1, true}, {"4", "IN_SERVICE", 6, true},
		{"5", "IN_SERVICE", -1, true}, {"6", "IN_SERVICE", 0, true},
	} {
		v, err := status.Latest(tc.id, ts)
		if err != nil || v == nil || v.Service() != tc.state || v.Bikes != tc.bikes || v.Fresh() != tc.fresh {
			t.Fatal(tc, v, err)
		}
	}
	// Explicitly pin the pre-existing parser on inputs without new codes.
	m, err = describe(snapshot.Pin{Synthetic: true, File: "2024_03_Marc_BicingNou_ESTACIONS.7z"}, start)
	if err != nil {
		t.Fatal(err)
	}
	body := statusColumns + "\n" + statusRow("1", report, "IN_SERVICE", "2", "5", ts)
	v, err := scan(strings.NewReader(body), &m, start, start.Add(time.Hour))
	if err != nil || m.Parser != "bcn-bicing-7z/v1" {
		t.Fatal(m, err)
	}
	b, err = json.Marshal(v)
	if err != nil || strings.Contains(string(b), "negative_bike") {
		t.Fatal("unexpected change to legacy index", err)
	}
}

func TestRejectUnexpectedInventory(t *testing.T) {
	start, _ := march(t)
	for _, counts := range []string{"1,2,-2,0", "NA,2,-2,0", "1,-1,2,0", "-1,NA,-1,0", "1,0,1,-1", "-0,1,1,0", "+1,0,1,0", "32768,32768,0,1"} {
		row := fmt.Sprintf("3,%s,NA,TRUE,IN_SERVICE,1,1,1,NA,%d,1,NA\n", counts, start.Unix())
		_, _, err := readCSV(t, statusColumns, row)
		checkCode(t, err, "schema_changed")
	}
}
