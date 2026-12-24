package portals

import (
	"fmt"
	"maps"
	"math"
	"time"

	gtfs "github.com/MobilityData/gtfs-realtime-bindings/golang/gtfs"
	"google.golang.org/protobuf/encoding/protowire"
)

// RTRowLimit bounds expanded stop updates and alert selectors per feed.
const RTRowLimit = 50000

// Trip and vehicle timestamps refer to the measurement, not the feed publication.
// The service date and start time are GTFS labels, potentially beyond 24:00:00.
func rtFields(kind string) []Field {
	fields := []Field{
		{"entity_index", "integer", "Zero-based position in this feed"},
		{"entity_id", "string", "Publisher ID, possibly repeated"},
		{"trip_id", "string", "GTFS trip ID"},
		{"route_id", "string", "GTFS route ID"},
		{"direction_id", "integer", "GTFS direction ID"},
		{"start_date", "string", "Trip service date (YYYYMMDD)"},
		{"start_time", "string", "Trip start on the service clock"},
		{"schedule_relationship", "string", "Trip schedule relationship"},
		{"stop_id", "string", "GTFS stop ID"},
	}
	if kind == "vehicle_positions" || kind == "trip_updates" {
		fields = append(fields,
			Field{"timestamp", "string", "Position or update timestamp (UTC)"},
			Field{"vehicle_id", "string", "Vehicle ID"},
			Field{"vehicle_label", "string", "Public vehicle label"},
			Field{"wheelchair_accessible", "string", "Vehicle accessibility status"},
			Field{"stop_sequence", "integer", "GTFS stop sequence"},
		)
	}
	switch kind {
	case "vehicle_positions":
		return append(fields,
			Field{"latitude", "number", "WGS84 latitude"},
			Field{"longitude", "number", "WGS84 longitude"},
			Field{"bearing", "number", "Degrees clockwise from true north"},
			Field{"speed_m_s", "number", "Speed in metres per second"},
			Field{"odometer_m", "number", "Odometer in metres"},
			Field{"status", "string", "Vehicle status relative to stop"},
			Field{"occupancy", "string", "Occupancy status"},
			Field{"occupancy_percentage", "integer", "Occupancy percentage"},
			Field{"congestion", "string", "Congestion level"},
		)
	case "trip_updates":
		return append(fields,
			Field{"delay_seconds", "integer", "Trip delay in seconds"},
			Field{"stop_update_index", "integer", "Zero-based stop update index within the trip"},
			Field{"stop_schedule_relationship", "string", "Stop schedule relationship"},
			Field{"arrival_time", "string", "Arrival event time (UTC)"},
			Field{"arrival_delay_seconds", "integer", "Arrival delay in seconds"},
			Field{"arrival_uncertainty_seconds", "integer", "Arrival uncertainty in seconds"},
			Field{"departure_time", "string", "Departure event time (UTC)"},
			Field{"departure_delay_seconds", "integer", "Departure delay in seconds"},
			Field{"departure_uncertainty_seconds", "integer", "Departure uncertainty in seconds"},
		)
	case "alerts":
		return append(fields,
			Field{"selector_index", "integer", "Zero-based index within informed_entity"},
			Field{"agency_id", "string", "Agency ID"},
			Field{"route_type", "integer", "Route type"},
			Field{"trip_route_id", "string", "Route ID in the nested trip descriptor"},
			Field{"trip_direction_id", "integer", "Direction ID in the nested trip descriptor"},
			Field{"cause", "string", "Alert cause"},
			Field{"effect", "string", "Alert effect"},
			Field{"severity", "string", "Alert severity"},
			Field{"active_periods", "array", "Ordered UTC intervals with optional start and exclusive end"},
			Field{"header_text", "array", "Ordered header translations"},
			Field{"description_text", "array", "Ordered description translations"},
			Field{"url", "array", "Ordered URL translations"},
		)
	}
	return nil
}

// Preserve the distinction between absent proto2 values and explicit zeroes.
// In particular, do not report an implicit schedule status or a delay of zero.
func rtString(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}
func rtInteger[T int32 | uint32](v *T) any {
	if v == nil {
		return nil
	}
	return int(*v)
}
func rtEnum[T fmt.Stringer](v *T) any {
	if v == nil {
		return nil
	}
	return (*v).String()
}
func rtInstant[T int64 | uint64](v *T) (any, error) {
	if v == nil {
		return nil, nil
	}
	if uint64(*v) > 253402300799 { // Last RFC 3339 second in year 9999.
		return nil, fail("schema_changed", "invalid GTFS-RT event timestamp")
	}
	return time.Unix(int64(*v), 0).UTC().Format(time.RFC3339), nil
}

func rtTrip(row map[string]any, t *gtfs.TripDescriptor) {
	if t == nil {
		return
	}
	row["trip_id"] = rtString(t.TripId)
	row["route_id"] = rtString(t.RouteId)
	row["direction_id"] = rtInteger(t.DirectionId)
	row["start_date"] = rtString(t.StartDate)
	row["start_time"] = rtString(t.StartTime)
	row["schedule_relationship"] = rtEnum(t.ScheduleRelationship)
}

// Binding v1.0.0 predates VehicleDescriptor.wheelchair_accessible. Read only
// its documented enum tag. Leave all other extension fields untouched.
var rtWheelchairNames = [...]string{"NO_VALUE", "UNKNOWN", "WHEELCHAIR_ACCESSIBLE", "WHEELCHAIR_INACCESSIBLE"}

func rtVehicle(row map[string]any, v *gtfs.VehicleDescriptor) error {
	if v == nil {
		return nil
	}
	row["vehicle_id"] = rtString(v.Id)
	row["vehicle_label"] = rtString(v.Label)
	for b := v.ProtoReflect().GetUnknown(); len(b) > 0; {
		num, typ, n := protowire.ConsumeField(b)
		if n < 0 {
			return fail("schema_changed", "malformed GTFS-RT vehicle extension")
		}
		if num == 4 {
			_, _, tagSize := protowire.ConsumeTag(b)
			code, m := protowire.ConsumeVarint(b[tagSize:n])
			if typ != protowire.VarintType || m < 0 || code >= uint64(len(rtWheelchairNames)) {
				return fail("schema_changed", "invalid GTFS-RT accessibility value")
			}
			row["wheelchair_accessible"] = rtWheelchairNames[code]
		}
		b = b[n:]
	}
	return nil
}

func rtPosition(row map[string]any, v *gtfs.VehiclePosition) error {
	rtTrip(row, v.Trip)
	if err := rtVehicle(row, v.Vehicle); err != nil {
		return err
	}
	instant, err := rtInstant(v.Timestamp)
	if err != nil {
		return err
	}
	row["timestamp"] = instant
	row["stop_id"] = rtString(v.StopId)
	row["stop_sequence"] = rtInteger(v.CurrentStopSequence)
	row["status"] = rtEnum(v.CurrentStatus)
	row["occupancy"] = rtEnum(v.OccupancyStatus)
	row["occupancy_percentage"] = rtInteger(v.OccupancyPercentage)
	row["congestion"] = rtEnum(v.CongestionLevel)
	if p := v.Position; p != nil {
		// Neither operator serves (0,0). Never invent a point for an
		// incomplete pair. Preserve the vehicle for non-spatial queries.
		lat, lon := float64(p.GetLatitude()), float64(p.GetLongitude())
		if p.Latitude != nil && p.Longitude != nil && math.Abs(lat) <= 90 && math.Abs(lon) <= 180 && (lat != 0 || lon != 0) {
			row["latitude"], row["longitude"] = lat, lon
		}
		if p.Bearing != nil && *p.Bearing >= 0 && *p.Bearing < 360 {
			row["bearing"] = float64(*p.Bearing)
		}
		if p.Speed != nil && *p.Speed >= 0 && !math.IsInf(float64(*p.Speed), 0) {
			row["speed_m_s"] = float64(*p.Speed)
		}
		if p.Odometer != nil && *p.Odometer >= 0 && !math.IsInf(*p.Odometer, 0) {
			row["odometer_m"] = *p.Odometer
		}
	}
	return nil
}

func rtEvent(row map[string]any, prefix string, e *gtfs.TripUpdate_StopTimeEvent) error {
	if e == nil {
		return nil
	}
	instant, err := rtInstant(e.Time)
	if err != nil {
		return err
	}
	row[prefix+"_time"] = instant
	row[prefix+"_delay_seconds"] = rtInteger(e.Delay)
	row[prefix+"_uncertainty_seconds"] = rtInteger(e.Uncertainty)
	return nil
}

// Language tags can repeat even when the texts differ. The source order
// remains significant. Never key a map by language or infer a missing tag.
func rtTranslations(t *gtfs.TranslatedString) any {
	if t == nil {
		return nil
	}
	out := make([]any, len(t.Translation))
	for i, x := range t.Translation {
		if x != nil {
			out[i] = map[string]any{"language": rtString(x.Language), "text": rtString(x.Text)}
		}
	}
	return out
}

func rtAlert(row map[string]any, a *gtfs.Alert) error {
	row["cause"] = rtEnum(a.Cause)
	row["effect"] = rtEnum(a.Effect)
	row["severity"] = rtEnum(a.SeverityLevel)
	row["header_text"] = rtTranslations(a.HeaderText)
	row["description_text"] = rtTranslations(a.DescriptionText)
	row["url"] = rtTranslations(a.Url)
	if len(a.ActivePeriod) > 0 {
		periods := make([]any, len(a.ActivePeriod))
		for i, p := range a.ActivePeriod {
			if p == nil || p.Start != nil && p.End != nil && *p.Start > *p.End {
				return fail("schema_changed", "invalid GTFS-RT active period")
			}
			start, err := rtInstant(p.Start)
			if err != nil {
				return err
			}
			end, err := rtInstant(p.End)
			if err != nil {
				return err
			}
			periods[i] = map[string]any{"start": start, "end": end}
		}
		row["active_periods"] = periods
	}
	return nil
}

func rtSelector(row map[string]any, s *gtfs.EntitySelector) {
	rtTrip(row, s.Trip)
	// Keep the nested trip qualifiers distinct from the top-level ones.
	row["trip_route_id"], row["trip_direction_id"] = row["route_id"], row["direction_id"]
	row["route_id"] = rtString(s.RouteId)
	row["direction_id"] = rtInteger(s.DirectionId)
	row["agency_id"] = rtString(s.AgencyId)
	row["route_type"] = rtInteger(s.RouteType)
	row["stop_id"] = rtString(s.StopId)
}

// Each update/selector produces one row. Cancellations and unscoped alerts
// remain visible even when the repeated child field is empty.
func rtRows(kind string, entities []*gtfs.FeedEntity) ([]map[string]any, error) {
	fields := rtFields(kind)
	bad := fail("schema_changed", "unexpected GTFS-RT entity or child")
	if len(fields) == 0 {
		return nil, bad
	}
	n := 0
	for _, e := range entities {
		if e == nil {
			return nil, bad
		}
		switch kind {
		case "vehicle_positions":
			if e.Vehicle == nil {
				return nil, bad
			}
			n++
		case "trip_updates":
			if e.TripUpdate == nil || e.TripUpdate.Trip == nil {
				return nil, bad
			}
			n += max(1, len(e.TripUpdate.StopTimeUpdate))
		case "alerts":
			if e.Alert == nil {
				return nil, bad
			}
			n += max(1, len(e.Alert.InformedEntity))
		}
		if n > RTRowLimit {
			return nil, fail("budget_exceeded", "GTFS-RT expansion exceeds 50000 rows")
		}
	}
	rows := make([]map[string]any, 0, n)
	for index, e := range entities {
		base := make(map[string]any, len(fields))
		for _, f := range fields {
			base[f.Name] = nil
		}
		base["entity_index"] = index
		base["entity_id"] = e.GetId()
		switch kind {
		case "vehicle_positions":
			if err := rtPosition(base, e.Vehicle); err != nil {
				return nil, err
			}
			rows = append(rows, base)
		case "trip_updates":
			t := e.TripUpdate
			rtTrip(base, t.Trip)
			if err := rtVehicle(base, t.Vehicle); err != nil {
				return nil, err
			}
			instant, err := rtInstant(t.Timestamp)
			if err != nil {
				return nil, err
			}
			base["timestamp"] = instant
			base["delay_seconds"] = rtInteger(t.Delay)
			if len(t.StopTimeUpdate) == 0 {
				rows = append(rows, base)
			}
			for i, s := range t.StopTimeUpdate {
				if s == nil {
					return nil, bad
				}
				r := maps.Clone(base)
				r["stop_update_index"] = i
				r["stop_id"] = rtString(s.StopId)
				r["stop_sequence"] = rtInteger(s.StopSequence)
				r["stop_schedule_relationship"] = rtEnum(s.ScheduleRelationship)
				if err := rtEvent(r, "arrival", s.Arrival); err != nil {
					return nil, err
				}
				if err := rtEvent(r, "departure", s.Departure); err != nil {
					return nil, err
				}
				rows = append(rows, r)
			}
		case "alerts":
			a := e.Alert
			if err := rtAlert(base, a); err != nil {
				return nil, err
			}
			if len(a.InformedEntity) == 0 {
				rows = append(rows, base)
			}
			for i, s := range a.InformedEntity {
				if s == nil {
					return nil, bad
				}
				r := maps.Clone(base)
				r["selector_index"] = i
				rtSelector(r, s)
				rows = append(rows, r)
			}
		}
	}
	return rows, nil
}
