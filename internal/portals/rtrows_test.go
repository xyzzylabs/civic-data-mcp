package portals

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	gtfs "github.com/MobilityData/gtfs-realtime-bindings/golang/gtfs"
	"google.golang.org/protobuf/proto"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func rtTestRows(t *testing.T, kind string, entities ...*gtfs.FeedEntity) []map[string]any {
	t.Helper()
	rows, err := rtRows(kind, entities)
	if err != nil {
		t.Fatal(err)
	}
	fields := rtFields(kind)
	if err := checkFields(fields, Request{}); err != nil {
		t.Fatal(err)
	}
	for i, r := range rows {
		if len(r) != len(fields) {
			t.Fatalf("row %d: unexpected fields %v", i, r)
		}
		for _, f := range fields {
			if _, ok := r[f.Name]; !ok {
				t.Fatalf("row %d missing %q", i, f.Name)
			}
		}
	}
	if _, err = json.Marshal(rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func rtExpect(t *testing.T, got, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if x, ok := got[k]; !ok || !reflect.DeepEqual(x, v) {
			t.Errorf("%s: got %#v, want %#v", k, x, v)
		}
	}
}

func TestRTRowsPositions(t *testing.T) {
	v := &gtfs.VehiclePosition{
		Trip:          &gtfs.TripDescriptor{TripId: proto.String("001"), RouteId: proto.String("R1")},
		Vehicle:       &gtfs.VehicleDescriptor{Id: proto.String("v1"), Label: proto.String("R1-123")},
		CurrentStatus: gtfs.VehiclePosition_STOPPED_AT.Enum(), StopId: proto.String("024"), Timestamp: proto.Uint64(1710000000),
		Position: &gtfs.Position{Latitude: proto.Float32(41.5), Longitude: proto.Float32(0), Speed: proto.Float32(0)},
	}
	v.Vehicle.ProtoReflect().SetUnknown([]byte{0x28, 1, 0x20, 3})
	id := proto.String("0")
	rows := rtTestRows(t, "vehicle_positions", &gtfs.FeedEntity{Id: id, Vehicle: v}, &gtfs.FeedEntity{Id: id, Vehicle: &gtfs.VehiclePosition{}})
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	rtExpect(t, rows[0], map[string]any{
		"entity_id": "0", "entity_index": 0, "trip_id": "001", "latitude": 41.5, "longitude": 0.0, "speed_m_s": 0.0,
		"status": "STOPPED_AT", "timestamp": "2024-03-09T16:00:00Z", "wheelchair_accessible": "WHEELCHAIR_INACCESSIBLE",
	})
	rtExpect(t, rows[1], map[string]any{"entity_index": 1, "entity_id": "0"})
	for k, v := range rows[1] {
		if k != "entity_id" && k != "entity_index" && v != nil {
			t.Fatal("invented", k, v)
		}
	}
	for _, p := range []*gtfs.Position{
		{Latitude: proto.Float32(0), Longitude: proto.Float32(0)},
		{Latitude: proto.Float32(41)},
		{Latitude: proto.Float32(91), Longitude: proto.Float32(-1)},
		{Latitude: proto.Float32(41), Longitude: proto.Float32(float32(math.Inf(1))), Bearing: proto.Float32(float32(math.NaN())), Speed: proto.Float32(float32(math.Inf(1))), Odometer: proto.Float64(math.Inf(-1))},
	} {
		v.Position = p
		r := rtTestRows(t, "vehicle_positions", &gtfs.FeedEntity{Id: id, Vehicle: v})[0]
		if r["latitude"] != nil || r["longitude"] != nil || r["stop_id"] != "024" {
			t.Fatal(r)
		}
	}
}

func TestRTRowsStopsAndCancellations(t *testing.T) {
	t1 := &gtfs.TripUpdate{
		Trip:  &gtfs.TripDescriptor{TripId: proto.String("001"), StartDate: proto.String("20261223"), StartTime: proto.String("26:00:00")},
		Delay: proto.Int32(-90),
		StopTimeUpdate: []*gtfs.TripUpdate_StopTimeUpdate{
			{StopId: proto.String("A"), Arrival: &gtfs.TripUpdate_StopTimeEvent{Delay: proto.Int32(0), Time: proto.Int64(1)}},
			{StopId: proto.String("B"), Departure: &gtfs.TripUpdate_StopTimeEvent{Delay: proto.Int32(-60), Uncertainty: proto.Int32(5)}, StopSequence: proto.Uint32(10)},
		},
	}
	t2 := &gtfs.TripUpdate{Trip: &gtfs.TripDescriptor{TripId: proto.String("002"), ScheduleRelationship: gtfs.TripDescriptor_CANCELED.Enum()}}
	rows := rtTestRows(t, "trip_updates", &gtfs.FeedEntity{Id: proto.String("s"), TripUpdate: t1}, &gtfs.FeedEntity{Id: proto.String("c"), TripUpdate: t2})
	if len(rows) != 3 {
		t.Fatal(rows)
	}
	rtExpect(t, rows[0], map[string]any{
		"start_time": "26:00:00", "start_date": "20261223", "stop_sequence": nil, "stop_update_index": 0,
		"arrival_time": "1970-01-01T00:00:01Z", "arrival_delay_seconds": 0, "departure_time": nil, "delay_seconds": -90,
	})
	rtExpect(t, rows[1], map[string]any{
		"departure_delay_seconds": -60, "departure_uncertainty_seconds": 5, "arrival_delay_seconds": nil,
		"stop_sequence": 10, "stop_update_index": 1, "entity_index": 0,
	})
	rtExpect(t, rows[2], map[string]any{"schedule_relationship": "CANCELED", "delay_seconds": nil, "stop_update_index": nil, "entity_index": 1})
}

func TestRTRowsAlertSelectors(t *testing.T) {
	a := &gtfs.Alert{
		InformedEntity: []*gtfs.EntitySelector{
			{RouteId: proto.String("A"), Trip: &gtfs.TripDescriptor{TripId: proto.String("01"), RouteId: proto.String("B")}},
			{StopId: proto.String("STOP")},
		},
		ActivePeriod: []*gtfs.TimeRange{{Start: proto.Uint64(1)}, {End: proto.Uint64(2)}},
		DescriptionText: &gtfs.TranslatedString{Translation: []*gtfs.TranslatedString_Translation{
			{Language: proto.String("es"), Text: proto.String("Uno")}, {Language: proto.String("es"), Text: proto.String("Dos")},
		}},
	}
	rows := rtTestRows(t, "alerts", &gtfs.FeedEntity{Id: proto.String("a"), Alert: a}, &gtfs.FeedEntity{Id: proto.String("a"), Alert: &gtfs.Alert{}})
	if len(rows) != 3 {
		t.Fatal(rows)
	}
	rtExpect(t, rows[0], map[string]any{
		"route_id": "A", "trip_route_id": "B", "stop_id": nil, "cause": nil, "header_text": nil,
		"active_periods": []any{
			map[string]any{"start": "1970-01-01T00:00:01Z", "end": nil},
			map[string]any{"start": nil, "end": "1970-01-01T00:00:02Z"},
		},
		"description_text": []any{
			map[string]any{"language": "es", "text": "Uno"},
			map[string]any{"language": "es", "text": "Dos"},
		},
	})
	rtExpect(t, rows[1], map[string]any{"selector_index": 1, "route_id": nil, "stop_id": "STOP"})
	rtExpect(t, rows[2], map[string]any{"selector_index": nil, "entity_index": 1})
}

func TestRTRowsRejectBadTimestampsAndExpansion(t *testing.T) {
	cases := []struct {
		kind   string
		entity *gtfs.FeedEntity
	}{
		{"vehicle_positions", &gtfs.FeedEntity{Vehicle: &gtfs.VehiclePosition{Timestamp: proto.Uint64(math.MaxUint64)}}},
		{"alerts", &gtfs.FeedEntity{Alert: &gtfs.Alert{ActivePeriod: []*gtfs.TimeRange{{Start: proto.Uint64(2), End: proto.Uint64(1)}}}}},
		{"trip_updates", &gtfs.FeedEntity{TripUpdate: &gtfs.TripUpdate{Trip: &gtfs.TripDescriptor{}, StopTimeUpdate: []*gtfs.TripUpdate_StopTimeUpdate{{Arrival: &gtfs.TripUpdate_StopTimeEvent{Time: proto.Int64(1710001234000)}}}}}},
	}
	for _, tc := range cases {
		if _, err := rtRows(tc.kind, []*gtfs.FeedEntity{tc.entity}); err == nil {
			t.Fatal("accepted malformed", tc.kind)
		}
	}

	huge := &gtfs.FeedEntity{Alert: &gtfs.Alert{InformedEntity: make([]*gtfs.EntitySelector, RTRowLimit+1)}}
	_, err := rtRows("alerts", []*gtfs.FeedEntity{huge})
	if e, ok := err.(*snapshot.Error); !ok || e.Code != "budget_exceeded" {
		t.Fatal(err)
	}
}

func TestRTRowsVehicleExtension(t *testing.T) {
	for _, wire := range [][]byte{{0x20, 0xff, 0x01}, {0x22, 0x01, 0x01}} {
		v := &gtfs.VehicleDescriptor{}
		v.ProtoReflect().SetUnknown(wire)
		if err := rtVehicle(map[string]any{}, v); err == nil {
			t.Fatal("invalid wheelchair field", wire)
		}
	}
}
