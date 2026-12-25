package rail

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Fixture counts are produced separately using the raw publisher tables.
func TestStaticReference(t *testing.T) {
	dir := os.Getenv("CIVIC_RAIL_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_RAIL_AUDIT to the verified operator directory")
	}
	read := func(publisher, name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, publisher, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, name := range []string{"fgc", "cercanias", "ld"} {
		t.Run(name, func(t *testing.T) {
			var want map[string]int
			var first, last, day string
			portal := "renfe"
			if name == "fgc" {
				portal = "fgc"
				var expected struct {
					First, Last, Date string
					Rows              map[string]int
					OnDay             struct{ Calls, Trips int } `json:"on_day"`
				}
				if err := json.Unmarshal(read(portal, "expected.json"), &expected); err != nil {
					t.Fatal(err)
				}
				want = expected.Rows
				want["active_trips"] = expected.OnDay.Trips
				want["active_stop_times"] = expected.OnDay.Calls
				first, last, day = expected.First, expected.Last, expected.Date
			} else {
				var expected map[string]struct{ Static map[string]int }
				if err := json.Unmarshal(read(portal, "expected.json"), &expected); err != nil {
					t.Fatal(err)
				}
				want = expected[name].Static
				first, last, day = strconv.Itoa(want["start"]), strconv.Itoa(want["end"]), strconv.Itoa(want["service_day"])
			}
			s, err := parseSchedule(t.Context(), read(portal, name+".zip"))
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]int{"stops": len(s.Stops), "trips": len(s.Trips), "routes": len(s.Routes), "stop_times": s.StopTimes, "trips_without_times": s.TripsWithoutTimes}
			for _, trip := range s.Trips {
				if s.Active(trip.ServiceID, day) {
					got["active_trips"]++
					got["active_stop_times"] += len(trip.Times)
				}
				for _, v := range trip.Times {
					if v.Arrival >= 86400 {
						got["arrivals_after_midnight"]++
					}
				}
			}
			for _, c := range s.services {
				if c.start != "" {
					got["calendar"]++
				}
				got["calendar_dates"] += len(c.exceptions)
			}
			t.Log(s.Timezone, s.StartDate, s.EndDate, got)
			if first != s.StartDate || last != s.EndDate || s.Timezone != "Europe/Madrid" {
				t.Error("wrong date range or timezone")
			}
			for k, v := range got {
				if v != want[k] {
					t.Errorf("%s: expected %d, got %d", k, want[k], v)
				}
			}
		})
	}
}
func testStaticFiles() map[string]string {
	return map[string]string{
		"agency.txt":         "agency_timezone  \r\nEurope/Madrid  \r\n",
		"calendar.txt":       "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,0,0,1,0,0,0,0,20261223,20270106\n",
		"calendar_dates.txt": "service_id,date,exception_type\nS,20261230,2\nS,20261231,1\n",
		"routes.txt":         "route_id,route_short_name,route_long_name\nR  ,R1,\"One, Two\"\n",
		"stops.txt":          "stop_id,stop_name,parent_station,stop_lat,stop_lon\n01,One,P,41.1,2.1\n02,Two,,41.2,2.2\nP,Station,,41.1,2.1\n",
		"trips.txt":          "\ufefftrip_id,service_id,route_id,trip_headsign\nT,S,R,Two\n",
		"stop_times.txt":     "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT,24:10:00,24:11:00,02,002\nT,23:59:00,23:59:30,01,001\n",
	}
}

func testStaticArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	writer := zip.NewWriter(&b)
	for name, contents := range files {
		f, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(contents)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestStaticCalendarAndTimes(t *testing.T) {
	files := testStaticFiles()
	files["calendar_dates.txt"] += "S,20261220,1\nS,20261201,2\n"
	files["trips.txt"] += "empty,S,R,Two\n"
	s, err := parseSchedule(t.Context(), testStaticArchive(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if s.StartDate != "20261220" || s.EndDate != "20270106" || s.Timezone != "Europe/Madrid" || s.TripsWithoutTimes != 1 {
		t.Fatal(s)
	}
	for date, want := range map[string]bool{"20261220": true, "20261223": true, "20261224": false, "20261230": false, "20261231": true, "20270106": true, "20270113": false, "20261232": false} {
		if s.Active("S", date) != want || s.Active("unknown", date) {
			t.Error(date)
		}
	}
	times := s.Trips["T"].Times
	if len(times) != 2 || times[0] != (StopTime{"01", 1, 86340, 86370}) || times[1] != (StopTime{"02", 2, 87000, 87060}) {
		t.Fatal(times)
	}
	if s.Routes["R"].LongName != "One, Two" || s.Stops["01"].ParentID != "P" || *s.Stops["01"].Lat != 41.1 {
		t.Fatal(s)
	}
	delete(files, "calendar.txt")
	files["stop_times.txt"] = strings.Replace(files["stop_times.txt"], "23:59:00,23:59:30", ",0:00:00", 1)
	s, err = parseSchedule(t.Context(), testStaticArchive(t, files))
	if err != nil || s.Active("S", "20261223") || !s.Active("S", "20261220") || s.StartDate != "20261220" || s.EndDate != "20261231" || s.Trips["T"].Times[0].Arrival != -1 || s.Trips["T"].Times[0].Departure != 0 {
		t.Fatal(s, err)
	}
}

func TestStaticCalendarValidation(t *testing.T) {
	for _, tc := range []struct{ name, file, from, to string }{
		{"timezone", "agency", "Europe/Madrid", "UTC"},
		{"weekday", "calendar", "0,0,1", "0,0,2"},
		{"date", "calendar", "20261223", "20260229"},
		{"range", "calendar", "20261223", "20270223"},
		{"exception", "calendar_dates", "20261231,1", "20261231,3"},
		{"duplicate exception", "calendar_dates", "20261231,1", "20261230,1"},
		{"duplicate stop", "stops", "02,Two", "01,Two"},
		{"duplicate column", "trips", "trip_headsign", "route_id"},
		{"orphan station", "stops", "One,P", "One,X"},
		{"station cycle", "stops", "Station,,", "Station,01,"},
		{"coordinates", "stops", "41.2", "NaN"},
		{"missing longitude", "stops", "41.2,2.2", "41.2,"},
		{"bounds", "stops", "41.2", "91"},
		{"missing service", "trips", "T,S", "T,U"},
		{"missing route", "trips", "T,S,R", "T,S,X"},
		{"orphan trip", "stop_times", "T,24", "X,24"},
		{"orphan stop", "stop_times", "02,002", "X,002"},
		{"duplicate sequence", "stop_times", "02,002", "02,1"},
		{"negative sequence", "stop_times", "02,002", "02,-1"},
		{"minutes", "stop_times", "24:10", "24:60"},
		{"seconds", "stop_times", "24:10:00", "24:10:60"},
		{"clock format", "stop_times", "24:10:00", "0:1:00"},
		{"rollover", "stop_times", "24:10:00", "0:10:00"},
		{"wrong columns", "trips", "T,S,R", "T,S,R,extra"},
		{"invalid utf8", "trips", "Two", "\xff"},
		{"oversized field", "trips", "Two", strings.Repeat("x", 70000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := testStaticFiles()
			file := tc.file + ".txt"
			files[file] = strings.Replace(files[file], tc.from, tc.to, 1)
			if _, err := parseSchedule(t.Context(), testStaticArchive(t, files)); err == nil {
				t.Fatal("unexpected success")
			}
		})
	}
}

func TestStaticArchiveBoundary(t *testing.T) {
	files := testStaticFiles()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := parseSchedule(ctx, testStaticArchive(t, files)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, name := range []string{"../stops.txt", "dir/stops.txt", "..\\stops.txt", "/tmp.txt", "trips.zip", "frequencies.txt"} {
		files[name] = "unwanted"
		if _, err := parseSchedule(t.Context(), testStaticArchive(t, files)); err == nil {
			t.Fatal(name)
		}
		delete(files, name)
	}
	files["shapes.txt"] = "unused side file"
	b := testStaticArchive(t, files)
	for _, raw := range [][]byte{
		b[:len(b)-10],
		bytes.ReplaceAll(b, []byte("shapes.txt"), []byte("routes.txt")),
		bytes.Replace(b, []byte("unused side file"), []byte("corrupt payload!"), 1),
		bytes.Replace(b, []byte("R  ,R1"), []byte("R  ,R2"), 1),
	} {
		if _, err := parseSchedule(t.Context(), raw); err == nil {
			t.Fatal("accepted corrupt ZIP")
		}
	}
	delete(files, "calendar.txt")
	delete(files, "calendar_dates.txt")
	if _, err := parseSchedule(t.Context(), testStaticArchive(t, files)); err == nil {
		t.Fatal("missing calendar")
	}
}
