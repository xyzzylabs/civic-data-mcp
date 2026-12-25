package transportnet

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/rail"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func fixture(t *testing.T, transfers string) (string, rail.Edition) {
	t.Helper()
	var raw bytes.Buffer
	archive := zip.NewWriter(&raw)
	add := func(name, body string) {
		w, err := archive.Create(name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	add("agency", "agency_timezone\nEurope/Madrid\n")
	add("calendar_dates", `service_id,date,exception_type
day,20261223,1
night,20261222,1
night,20261225,1
spring,20260329,1
fall,20261025,1
day,20261224,2
day,20261225,1
`)
	add("stops", `stop_id,stop_name,stop_lat,stop_lon,parent_station
01,Origin,41,2,
B,Interchange,41.1,2.1,
B1,Platform one,41.1,2.1,B
B2,Platform two,41.1,2.1,B
C,Destination,41.2,2.2,
X,Unlocated,,,
D,Distant,41.3,2.3,
`)
	add("routes", "route_id,route_short_name\nline,L1\n")
	add("trips", `trip_id,route_id,service_id
slow,line,day
inbound,line,day
outbound,line,day
rushed,line,day
missing,line,day
overnight,line,night
spring,line,spring
fall,line,fall
cross,line,day
`)
	add("stop_times", `trip_id,stop_id,stop_sequence,arrival_time,departure_time,pickup_type,drop_off_type,timepoint
slow,01,1,08:02:00,08:02:00,0,1,1
slow,C,2,09:00:00,09:00:00,1,0,1
inbound,01,1,08:05:00,08:05:00,0,1,1
inbound,C,2,08:06:00,08:06:00,0,1,1
inbound,C,3,08:07:00,08:07:00,0,0,0
inbound,C,4,,,0,0,1
inbound,B1,5,08:10:00,08:10:00,1,0,1
outbound,B2,1,08:15:00,08:15:00,0,1,1
outbound,C,2,08:30:00,08:30:00,1,0,1
rushed,B2,1,08:14:00,08:14:00,0,1,1
rushed,C,2,08:20:00,08:20:00,0,0,1
overnight,01,1,24:01:00,24:01:00,0,0,1
overnight,X,2,24:09:00,24:09:00,0,0,1
spring,01,1,01:00:00,01:00:00,0,0,1
spring,C,2,03:00:00,03:00:00,0,0,1
fall,01,1,01:00:00,01:00:00,0,0,1
fall,C,2,02:00:00,02:00:00,0,0,1
cross,D,1,08:17:00,08:17:00,0,0,1
cross,C,2,08:21:00,08:21:00,0,0,1
`)
	if transfers != "" {
		add("transfers", "from_stop_id,to_stop_id,transfer_type,min_transfer_time,from_route_id\n"+transfers)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	path := filepath.Join(root, "input.zip")
	if err := os.WriteFile(path, raw.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	receipt := fmt.Sprintf(`{"source":"fgc","sha256":"%s","fetched_at":"2026-12-19T13:00:00Z"}`, snapshot.Hash(raw.Bytes()))
	e, err := rail.Import(root, path, strings.NewReader(receipt))
	if err != nil {
		t.Fatal(err)
	}
	return root, e
}

func query(e rail.Edition) Query {
	return Query{ScheduleID: e.ID, OriginID: "01", Departure: "2026-12-23T08:00:00+01:00", Budget: 30}
}

func TestScheduledRouting(t *testing.T) {
	root, e := fixture(t, "")
	q := RouteQuery{query(e), "C"}
	r, err := route(t.Context(), root, q)
	if err != nil || r.Status != "reached" || len(r.Rows) != 2 || *r.Elapsed != 1800 || r.Rows[0].WaitSeconds != 300 || r.Rows[1].ChangeSeconds != 300 || r.Rows[1].WaitSeconds != 0 || r.Rows[0].To != "B1" || r.Rows[1].From != "B2" || r.Missing != 1 {
		t.Fatal(err, r)
	}
	digest := r.SHA
	r.SHA = ""
	raw, _ := json.Marshal(r)
	if snapshot.Hash(raw) != digest {
		t.Fatal("receipt differs")
	}
	q.Budget = 29
	short, err := route(t.Context(), root, q)
	if err != nil || short.Status != "no_route_in_budget" || short.Elapsed != nil || len(short.Rows) != 0 {
		t.Fatal(err, short)
	}
	zero := 0
	q.Budget = 60
	q.Transfers = &zero
	direct, err := route(t.Context(), root, q)
	if err != nil || len(direct.Rows) != 1 || *direct.Elapsed != 3600 {
		t.Fatal(err, direct)
	}
	q.Destination = "01"
	same, err := route(t.Context(), root, q)
	if err != nil || len(same.Rows) != 0 || *same.Elapsed != 0 {
		t.Fatal(err, same)
	}
	q.OriginID = "01"
	q.Destination = "C"
	q.Departure = "2026-12-24T08:00:00+01:00"
	off, err := route(t.Context(), root, q)
	if err != nil || off.Status != "no_route_in_budget" {
		t.Fatal(err, off)
	}
}

func TestTransferConstraints(t *testing.T) {
	for _, tc := range []struct {
		rules string
		want  int
	}{
		{"B1,B2,3,,\n", 3600},
		{"B1,B2,2,301,line\n", 3600},
		{"B,D,2,420,\n", 1260},
		{"B,D,2,421,\n", 1800},
		{"B,D,2,300,line\n", 1800},
		{"B1,B2,2,-1,\n", -1},
	} {
		root, e := fixture(t, tc.rules)
		q := RouteQuery{query(e), "C"}
		q.Budget = 60
		r, err := route(t.Context(), root, q)
		if tc.want < 0 {
			if err == nil {
				t.Fatal("invalid transfer accepted")
			}
			continue
		}
		if err != nil || r.Elapsed == nil || *r.Elapsed != tc.want {
			t.Fatal(tc, err, r)
		}
	}
}

func TestOvernightAndDST(t *testing.T) {
	root, e := fixture(t, "")
	for _, tc := range []struct {
		start, date, dest, end string
		elapsed                int
	}{
		{"2026-12-23T00:00:00+01:00", "20261222", "X", "2026-12-23T00:09:00+01:00", 540},
		{"2026-12-26T00:00:00+01:00", "20261225", "X", "2026-12-26T00:09:00+01:00", 540},
		{"2026-12-22T23:59:00+01:00", "20261222", "X", "2026-12-23T00:09:00+01:00", 600},
		{"2026-03-29T00:00:00+01:00", "20260329", "C", "2026-03-29T03:00:00+02:00", 7200},
		{"2026-10-25T02:00:00+02:00", "20261025", "C", "2026-10-25T02:00:00+01:00", 3600},
	} {
		q := RouteQuery{query(e), tc.dest}
		q.Departure = tc.start
		q.Budget = 120
		r, err := route(t.Context(), root, q)
		if err != nil || r.Arrival != tc.end || r.Elapsed == nil || *r.Elapsed != tc.elapsed || len(r.Rows) != 1 || r.Rows[0].ServiceDate != tc.date {
			t.Fatal(tc, err, r)
		}
	}
}

func TestStationPagesAndOpportunityWeights(t *testing.T) {
	root, e := fixture(t, "")
	q := IsoQuery{Query: query(e), Limit: 2, Geometry: "walk_catchments"}
	a, err := isochrone(t.Context(), root, q)
	if err != nil || a.Reachable != 3 || len(a.Rows) != 2 || a.Next == nil || *a.Next != 2 || a.Map.Matched != 3 || len(a.Map.Features) != 2 {
		t.Fatal(err, a)
	}
	ring := a.Map.Features[0].Geometry.Coordinates.([][][]float64)[0]
	if len(ring) != 49 || ring[0][0] != ring[48][0] || ring[0][1] != ring[48][1] || ring[0][0] != 2 || ring[0][1] < 41 {
		t.Fatal("invalid walk polygon")
	}
	q.Offset = 2
	b, err := isochrone(t.Context(), root, q)
	if err != nil || len(b.Rows) != 1 || b.Map.Features[0].Geometry.Type != "Point" || b.Rows[0].Station != "C" || b.Rows[0].Reach != 0 || b.Next != nil {
		t.Fatal(err, b)
	}
	targets := []Target{{"start", 41, 2, 0}, {"byB", 41.1001, 2.1, 3}, {"C", 41.2, 2.2, 5}, {"byC", 41.2001, 2.2, 2}}
	aq := AccessQuery{query(e), Walk{}, targets}
	acc, err := access(t.Context(), root, aq)
	if err != nil || acc.Access.Weight != 11 || acc.Access.ReachedWeight != 9 || acc.Access.Reached != 3 || acc.Rows[3].Elapsed != nil || len(acc.Map.Features) != 4 || *acc.Rows[1].WalkSeconds != 9 {
		t.Fatal(err, acc)
	}
	aq.Departure = "2026-12-23T00:00:00+01:00"
	acc, err = access(t.Context(), root, aq)
	if err != nil || acc.Unlocated != 1 || acc.Access.Unknown != 3 || acc.Rows[3].Status != "unknown" {
		t.Fatal(err, acc)
	}
}

func TestToolGuards(t *testing.T) {
	root, e := fixture(t, "")
	tools := Tools()
	req := map[string]any{"schedule_id": e.ID, "origin_stop_id": "01", "departure": "2026-12-23T07:00:00Z", "budget_minutes": 30}
	call := func(i int, valid bool) error {
		t.Helper()
		raw, _ := json.Marshal(req)
		v, err := tools[i].Run(root, raw)
		if (err == nil) != valid {
			t.Fatal(req, err)
		}
		if valid {
			out, _ := json.Marshal(v)
			var obj any
			if json.Unmarshal(out, &obj) != nil {
				t.Fatal("not json")
			}
			schema, e := tools[i].Output.Resolve(nil)
			if e != nil {
				t.Fatal(e)
			}
			if err := schema.Validate(obj); err != nil {
				t.Fatal(err)
			}
		}
		return err
	}
	call(0, false)
	req["destination_stop_id"] = "C"
	call(0, true)
	req["max_transfers"] = nil
	call(0, false)
	req["max_transfers"] = 5
	call(0, false)
	req["max_transfers"] = 0
	call(0, true)
	req["destination_stop_id"] = "unknown"
	call(0, false)
	delete(req, "destination_stop_id")
	call(1, true)
	req["targets"] = []Target{{"id", 41, 2, 1}}
	call(2, true)
	req["targets"] = []Target{{"id", 41, 2, 1}, {"id", 42, 3, 1}}
	call(2, false)
	req["targets"] = []Target{{"id", 91, 2, 1}}
	call(2, false)
	delete(req, "targets")
	req["departure"] = "2026-12-23T07:00:00"
	call(1, false)
	req["departure"] = "2026-12-23T07:00:00-00:00"
	call(1, false)
	req["departure"] = "2027-12-23T07:00:00Z"
	call(1, false)
	req["departure"] = "2026-12-23T07:00:00Z"
	path := filepath.Join(root, "gtfs-archives", e.SHA256+".zip")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("altered"), 0600); err != nil {
		t.Fatal(err)
	}
	var se *snapshot.Error
	if err := call(1, false); !errors.As(err, &se) || se.Code != "digest_mismatch" {
		t.Fatal("cache masked digest mismatch", err)
	}
}
