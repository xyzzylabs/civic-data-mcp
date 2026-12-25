package portals

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	gtfs "github.com/MobilityData/gtfs-realtime-bindings/golang/gtfs"
	"google.golang.org/protobuf/proto"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestRTFeedBoundaries(t *testing.T) {
	spec, _ := rtSpec("fgc", "vehicle_positions")
	const id = "0123456789abcdef0123456789abcdef"
	expected := fgcRTBase + spec.DatasetID + "/files/" + id
	good := `{"total_count":1,"results":[{"file":{"filename":"vehicleposition.pb","format":"pb","id":"` + id + `","url":"` + expected + `"}}]}`
	if u, err := fgcFileURL(spec, []byte(good)); err != nil || u != expected || !realTimeURL(expected) || !realTimeURL(fgcRecordURL(spec)) {
		t.Fatal(u, err)
	}
	for _, bad := range []string{strings.Replace(good, id, "../file", 1), strings.Replace(good, expected, expected+"?redirect=1", 1), strings.Replace(good, "vehicleposition.pb", "alerts.pb", 1), strings.Replace(good, "dadesobertes.fgc.cat", "example.com", 1), strings.Replace(good, "total_count\":1", "total_count\":0", 1), strings.Replace(good, `"format":"pb"`, `"format":"pb","format":"pb"`, 1)} {
		if _, err := fgcFileURL(spec, []byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	s, _ := rtSpec("renfe", "vehicle_positions")
	r := ckanResource{ID: s.ResourceID, URL: renfeRTBase + s.Alias + ".pb", Format: "GTFS-RT"}
	if r.mode("renfe", s.DatasetID) != "gtfs_rt_pb" || !permitted("renfe", r.URL) || !realTimeURL(r.URL) || permitted("fgc", r.URL) {
		t.Fatal(r)
	}
	if r.mode("renfe", ckanPID) != "metadata" {
		t.Fatal("cross-package resource")
	}
	r.URL = renfeRTBase + "alerts.pb"
	r.Active = true
	if r.mode("renfe", s.DatasetID) != "metadata" {
		t.Fatal("resource swap")
	}
	for _, u := range []string{r.URL + "?foo=1", renfeRTBase + "x", renfeRTBase + "../alerts.pb", renfeRTBase + "alerts.pb#other"} {
		if permitted("renfe", u) {
			t.Fatal(u)
		}
	}
}

func TestRTStrictMessages(t *testing.T) {
	for _, key := range []string{"url", "active_periods", "description_text", "header_text"} {
		if err := checkRTFields(rtFields("alerts"), Request{Filters: map[string]string{"stop_id": "missing", key: ""}}); err == nil {
			t.Fatal("accepted a non-scalar filter", key)
		}
	}
	s, _ := rtSpec("renfe", "trip_updates")
	valid := `{"header":{"gtfsRealtimeVersion":"2.0"},"entity":[{"id":"0","tripUpdate":{"trip":{"tripId":"007"},"vehicle":{"wheelchairAccessible":"WHEELCHAIR_ACCESSIBLE"},"delay":0}}]}`
	rows, info, err := decodeRT([]byte(valid), "json", s)
	if err != nil || len(rows) != 1 || rows[0]["wheelchair_accessible"] != "WHEELCHAIR_ACCESSIBLE" || rows[0]["delay_seconds"] != 0 || info.Timestamp != "" {
		t.Fatal(rows, info, err)
	}
	for _, bad := range []string{"{}", valid + "{}", strings.Replace(valid, `"2.0"`, `"3.0"`, 1), strings.Replace(valid, `"0"`, `""`, 1), strings.Replace(valid, `"id"`, `"id":"wrong","id"`, 1), strings.Replace(valid, `"tripId"`, `"unknown"`, 1), strings.Replace(valid, `"id"`, `"isDeleted":true,"id"`, 1), strings.Replace(valid, `"id"`, `"vehicle":{},"id"`, 1), strings.Replace(valid, `"gtfsRealtimeVersion"`, `"incrementality":"DIFFERENTIAL","gtfsRealtimeVersion"`, 1), strings.Replace(valid, `"WHEELCHAIR_ACCESSIBLE"`, `"BAD"`, 1)} {
		if _, _, err := decodeRT([]byte(bad), "json", s); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if _, _, err := decodeRT([]byte(valid), "protobuf", s); err == nil {
		t.Fatal("expected a binary message")
	}
	if _, _, err := decodeRT([]byte{10, 255, 255}, "protobuf", s); err == nil {
		t.Fatal("truncated message")
	}
	if _, _, err := decodeRT(make([]byte, 2<<20+1), "protobuf", s); err == nil {
		t.Fatal("excessive message")
	}
	if _, _, err := decodeRT([]byte(valid), "json", rtFeeds[0]); err == nil {
		t.Fatal("wrong entity type")
	}
	empty, meta, err := decodeRT([]byte(`{"header":{"gtfsRealtimeVersion":"1.0"}}`), "json", s)
	if err != nil || len(empty) != 0 || meta.Entities != 0 {
		t.Fatal(empty, meta, err)
	}
}

func TestRTAgeAndStableRequery(t *testing.T) {
	store := t.TempDir()
	s, _ := rtSpec("fgc", "vehicle_positions")
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	t0 := uint64(now.Unix())
	for _, tc := range []struct {
		age  int
		want string
	}{{-1, "future"}, {0, "within_threshold"}, {90, "within_threshold"}, {91, "stale"}} {
		info := RTInfo{Threshold: 90, Timestamp: now.Add(-time.Duration(tc.age) * time.Second).Format(time.RFC3339)}
		if err := info.at(Source{AccessDate: "2026-12-23", FetchedAt: now.Format(time.RFC3339)}); err != nil || info.Freshness != tc.want {
			t.Fatal(info, err)
		}
	}
	feed := gtfs.FeedMessage{Header: &gtfs.FeedHeader{GtfsRealtimeVersion: proto.String("2.0"), Timestamp: proto.Uint64(t0 - 12)}, Entity: []*gtfs.FeedEntity{
		{Id: proto.String("0"), Vehicle: &gtfs.VehiclePosition{StopId: proto.String("01"), Timestamp: proto.Uint64(t0 - 100)}},
		{Id: proto.String("0"), Vehicle: &gtfs.VehiclePosition{StopId: proto.String("02")}},
	}}
	b, err := proto.Marshal(&feed)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	root := fgcRTBase + s.DatasetID
	target := root + "/files/" + id
	fixture := map[string]string{
		root:            `{"dataset_id":"` + s.DatasetID + `","has_records":true,"data_visible":true,"metas":{"default":{"title":"Positions"}},"fields":[{"name":"file","type":"file"}]}`,
		fgcRecordURL(s): `{"total_count":1,"results":[{"file":{"filename":"vehicleposition.pb","format":"pb","id":"` + id + `","url":"` + target + `"}}]}`,
		target:          string(b),
	}
	read := func(_ context.Context, u string) (payload, error) {
		body, ok := fixture[u]
		if !ok {
			t.Fatal("unexpected URL", u)
		}
		in := odsTestInput(u, body)
		in.FetchedAt = now.Format(time.RFC3339)
		return in, nil
	}
	q := Request{Portal: s.Portal, DatasetID: s.Alias, Filters: map[string]string{"stop_id": "01"}, Columns: []string{"entity_index"}}
	page, in, err := execute(t.Context(), "query", q, read)
	if err != nil || len(in) != 3 || *page.Total != 1 || page.Realtime.DuplicateIDs != 1 || page.Realtime.StaleObservations != 1 || page.Realtime.MissingTimestamp != 1 || page.Realtime.MissingPosition != 2 {
		t.Fatal(page, err)
	}
	saved, err := save(store, page, in)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Replay(t.Context(), store, Lookup{ID: saved.CaptureID})
	if err != nil || !reflect.DeepEqual(got, saved) {
		t.Fatal(got, err)
	}
	second, err := ReadRT(t.Context(), store, RTRequest{ID: saved.CaptureID, Offset: 1, Limit: 1})
	if err != nil || *second.Total != 2 || second.Rows[0]["stop_id"] != "02" || second.CaptureID != "" || second.Realtime.SourceCaptureID != saved.CaptureID {
		t.Fatal(second, err)
	}
	if _, err := ReadRT(t.Context(), store, RTRequest{ID: saved.CaptureID, Columns: []string{"invented"}}); err == nil {
		t.Fatal("unexpected projection")
	}
	name := filepath.Join(store, pages, saved.CaptureID+".json")
	if err := os.Chmod(name, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, b, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRT(t.Context(), store, RTRequest{ID: saved.CaptureID}); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
}

func TestRTIndependentSamples(t *testing.T) {
	root := os.Getenv("CIVIC_GTFS_AUDIT")
	if root == "" {
		t.Skip("set CIVIC_GTFS_AUDIT to the operator reference directory")
	}
	for _, portal := range []string{"fgc", "renfe"} {
		var want map[string]struct {
			Entities, Rows int
			Duplicates     int `json:"duplicate_ids"`
			Timestamp      int64
		}
		read := func(name string) []byte {
			b, err := os.ReadFile(filepath.Join(root, portal, name))
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		if err := json.Unmarshal(read("expected.json"), &want); err != nil {
			t.Fatal(err)
		}
		if len(want) != map[string]int{"fgc": 6, "renfe": 10}[portal] {
			t.Fatal("incomplete reference", portal)
		}
		for file, ref := range want {
			alias := strings.ReplaceAll(strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)), "-", "_")
			s, ok := rtSpec(portal, alias)
			if !ok {
				t.Fatal(file)
			}
			enc := "protobuf"
			if strings.HasSuffix(file, ".json") {
				enc = "json"
			}
			rows, meta, err := decodeRT(read(file), enc, s)
			if err != nil || len(rows) != ref.Rows || meta.Entities != ref.Entities || meta.DuplicateIDs != ref.Duplicates || meta.Timestamp != time.Unix(ref.Timestamp, 0).UTC().Format(time.RFC3339) {
				t.Fatal(portal, file, meta, err)
			}
			if portal == "renfe" && enc == "protobuf" {
				jsonRows, _, err := decodeRT(read(alias+".json"), "json", s)
				if err != nil || !reflect.DeepEqual(rows, jsonRows) {
					t.Fatal("PB/JSON rows differ", file, err)
				}
			}
			t.Log(portal, file, meta.Entities, meta.Rows, meta.DuplicateIDs)
		}
	}
}
func TestRTProbeAndDeepPages(t *testing.T) {
	spec, _ := rtSpec("fgc", "alerts")
	entry := strings.Replace(odsTestEntry, `"stops"`, `"`+spec.DatasetID+`"`, 1)
	page := odsTestInput(ODSCatalogURL("fgc", 0), `{"total_count":1,"results":[`+entry+"]}")
	seeds, n, err := DiscoveryPage("fgc", 0, page.Source, page.Data)
	if err != nil || n != 1 || len(seeds[0].Options) != 2 {
		t.Fatal(seeds, err)
	}
	s := seeds[0]
	id := strings.Repeat("a", 32)
	file := fgcRTBase + spec.DatasetID + "/files/" + id
	record := `{"total_count":1,"results":[{"file":{"filename":"alerts.pb","format":"pb","id":"` + id + `","url":"` + file + `"}}]}`
	var data []byte
	read := func(_ context.Context, u string) (payload, error) {
		var in payload
		switch u {
		case fgcRecordURL(spec):
			in = odsTestInput(u, record)
		case file:
			if data == nil {
				return payload{}, fail("fetch_failed", "file unavailable")
			}
			in = odsTestInput(u, string(data))
		default:
			t.Fatal(u)
		}
		in.FetchedAt = "2026-12-23T12:00:00Z"
		return in, nil
	}
	store := t.TempDir()
	for _, raw := range [][]byte{nil, []byte("malformed feed")} {
		data = raw
		a := probe(t.Context(), store, s, s.Options[0], read)
		if len(a.URLs) != 2 || a.CaptureID != "" || !s.MatchesFailure(t.Context(), a) {
			t.Fatal(a)
		}
		a.URLs[1] = file + "?redirect=1"
		if s.MatchesFailure(t.Context(), a) {
			t.Fatal("unbound endpoint")
		}
		a.URLs[1] = file
		a.FGCRecord[0] ^= 1
		if s.MatchesFailure(t.Context(), a) {
			t.Fatal("modified file descriptor")
		}
	}
	selectors := make([]*gtfs.EntitySelector, 10002)
	for i := range selectors {
		selectors[i] = &gtfs.EntitySelector{StopId: proto.String("01")}
	}
	data, err = proto.Marshal(&gtfs.FeedMessage{Header: &gtfs.FeedHeader{GtfsRealtimeVersion: proto.String("2.0")}, Entity: []*gtfs.FeedEntity{{Id: proto.String("notice"), Alert: &gtfs.Alert{InformedEntity: selectors}}}})
	if err != nil {
		t.Fatal(err)
	}
	a := probe(t.Context(), store, s, s.Options[0], read)
	if a.Code != "sampled" || a.FGCRecord != nil {
		t.Fatal(a)
	}
	for _, offset := range []int{10000, 10001} {
		got, err := ReadRT(t.Context(), store, RTRequest{ID: a.CaptureID, Limit: 1, Offset: offset})
		if err != nil || *got.Total != len(selectors) || len(got.Rows) != 1 || got.More != (offset == 10000) || got.More && (got.NextOffset == nil || *got.NextOffset != 10001) {
			t.Fatal(got, err)
		}
	}
	if _, err := ReadRT(t.Context(), store, RTRequest{ID: a.CaptureID, Offset: RTRowLimit + 1}); err == nil {
		t.Fatal("offset beyond expansion limit")
	}
}

func TestRTAllSavedPages(t *testing.T) {
	root := os.Getenv("CIVIC_GTFS_AUDIT")
	if root == "" {
		t.Skip("set CIVIC_GTFS_AUDIT to the operator reference directory")
	}
	store := filepath.Join(root, "store")
	files, err := filepath.Glob(filepath.Join(store, pages, "*.json"))
	if err != nil || len(files) != 13 {
		t.Fatal(len(files), err)
	}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var c capture
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatal(err)
		}
		id := strings.TrimSuffix(filepath.Base(file), ".json")
		saved, err := Replay(t.Context(), store, Lookup{ID: id})
		if err != nil || saved.Realtime == nil {
			t.Fatal(file, err)
		}
		spec, _ := rtSpec(c.Request.Portal, c.Request.DatasetID)
		want, _, err := decodeRT(c.Inputs[len(c.Inputs)-1].Data, saved.Realtime.Encoding, spec)
		if err != nil {
			t.Fatal(err)
		}
		offset := 0
		for {
			result, err := ReadRT(t.Context(), store, RTRequest{ID: id, Limit: 20, Offset: offset})
			end := min(offset+20, len(want))
			if err != nil || *result.Total != len(want) || !reflect.DeepEqual(result.Rows, want[offset:end]) || result.More != (end < len(want)) {
				t.Fatal(file, offset, err)
			}
			if !result.More {
				break
			}
			if result.NextOffset == nil || *result.NextOffset != end {
				t.Fatal(file, offset)
			}
			offset = *result.NextOffset
		}
		t.Log(spec.Portal, spec.Alias, saved.Realtime.Encoding, len(want))
	}
}

func TestRTFGCTripWarning(t *testing.T) {
	spec, _ := rtSpec("fgc", "trip_updates")
	warning := "<br />\n<b>Warning</b>:  Undefined property: stdClass::$trip in <b>/test/feed/TripUpdates.php</b> on line <b>119</b><br />\n"
	msg := gtfs.FeedMessage{Header: &gtfs.FeedHeader{GtfsRealtimeVersion: proto.String("2.0")}}
	b, err := proto.Marshal(&msg)
	if err != nil {
		t.Fatal(err)
	}
	good := append([]byte(warning), b...)
	_, info, err := decodeRT(good, "protobuf", spec)
	if err != nil || info.PublisherWarnings != 1 || info.PrefixBytes != len(warning) {
		t.Fatal(info, err)
	}
	for _, prefix := range []string{"<br />\n", warning + "x", strings.Repeat(warning, 33), strings.Replace(warning, "$trip", "$other", 1), warning + "<p>junk</p>"} {
		if _, _, err := decodeRT(append([]byte(prefix), b...), "protobuf", spec); err == nil {
			t.Fatal("unreviewed prefix")
		}
	}
	other, _ := rtSpec("renfe", "trip_updates")
	if _, _, err := decodeRT(good, "protobuf", other); err == nil {
		t.Fatal("unexpected prefix outside FGC")
	}
}

func TestRTCapturedWarning(t *testing.T) {
	dir := os.Getenv("CIVIC_RAIL_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_RAIL_AUDIT to the verified operator directory")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "recovery", "sample.pb"))
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := rtSpec("fgc", "trip_updates")
	rows, info, err := decodeRT(raw, "protobuf", spec)
	if err != nil || info.PublisherWarnings != 7 || info.PrefixBytes != 1367 || info.Entities != 70 || len(rows) != 904 {
		t.Fatal(info, err)
	}
	clean, _, err := decodeRT(raw[info.PrefixBytes:], "protobuf", spec)
	if err != nil || !reflect.DeepEqual(rows, clean) {
		t.Fatal("different recovered content", err)
	}
}
