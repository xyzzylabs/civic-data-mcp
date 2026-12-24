package portals

import (
	"bytes"
	"regexp"
	"strings"
	"sync"
	"time"

	gtfs "github.com/MobilityData/gtfs-realtime-bindings/golang/gtfs"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

// RTInfo describes the entire feed, separately from the paged row count.
// All clock comparisons are made against the recorded receipt, including replay.
type RTInfo struct {
	Kind               string `json:"kind"`
	Service            string `json:"service"`
	Encoding           string `json:"encoding"`
	Version            string `json:"gtfs_realtime_version"`
	Entities           int    `json:"entities"`
	Rows               int    `json:"rows"`
	DuplicateIDs       int    `json:"duplicate_ids"`
	Timestamp          string `json:"feed_timestamp,omitempty"`
	FetchedAt          string `json:"fetched_at"`
	Age                *int64 `json:"feed_age_seconds,omitempty"`
	Threshold          int    `json:"age_threshold_seconds"`
	Freshness          string `json:"feed_freshness"`
	MissingPosition    int    `json:"vehicles_without_position"`
	MissingTimestamp   int    `json:"entities_without_observation_time"`
	StaleObservations  int    `json:"stale_observations"`
	FutureObservations int    `json:"future_observations"`
	PublisherWarnings  int    `json:"publisher_warnings,omitempty"`
	PrefixBytes        int    `json:"warning_prefix_bytes,omitempty"`
	SourceCaptureID    string `json:"source_capture_id,omitempty"`
	times              []uint64
}

func (i *RTInfo) at(s Source) error {
	t, err := time.Parse(time.RFC3339, s.FetchedAt)
	if err != nil || t.UTC().Format(time.DateOnly) != s.AccessDate {
		return fail("schema_changed", "invalid realtime retrieval time")
	}
	i.FetchedAt = s.FetchedAt
	i.Freshness = "unknown"
	if i.Timestamp != "" {
		published, err := time.Parse(time.RFC3339, i.Timestamp)
		if err != nil {
			return fail("schema_changed", "invalid feed timestamp")
		}
		age := t.Unix() - published.Unix()
		i.Age = &age
		switch {
		case age < 0:
			i.Freshness = "future"
		case age > int64(i.Threshold):
			i.Freshness = "stale"
		default:
			i.Freshness = "within_threshold"
		}
	}
	for _, ts := range i.times {
		age := t.Unix() - int64(ts)
		if age < 0 {
			i.FutureObservations++
		} else if age > int64(i.Threshold) {
			i.StaleObservations++
		}
	}
	i.times = nil
	return nil
}

// The Go 1.25-compatible bindings predate VehicleDescriptor field 4.
// Extend the JSON descriptor with this one published enum, then use the same
// wire decoder for both formats. Keep strict unknown-field checks in JSON.
// https://gtfs.org/documentation/realtime/reference/ (accessed 2026-12-23).
var renfeJSONDescriptor = sync.OnceValues(func() (protoreflect.MessageDescriptor, error) {
	file := protodesc.ToFileDescriptorProto((&gtfs.FeedMessage{}).ProtoReflect().Descriptor().ParentFile())
	for _, m := range file.MessageType {
		if m.GetName() != "VehicleDescriptor" {
			continue
		}
		for _, f := range m.Field {
			if f.GetNumber() == 4 {
				return (&gtfs.FeedMessage{}).ProtoReflect().Descriptor(), nil
			}
		}
		enum := &descriptorpb.EnumDescriptorProto{Name: proto.String("WheelchairAccessible")}
		for n, name := range rtWheelchairNames {
			enum.Value = append(enum.Value, &descriptorpb.EnumValueDescriptorProto{Name: proto.String(name), Number: proto.Int32(int32(n))})
		}
		m.EnumType = append(m.EnumType, enum)
		m.Field = append(m.Field, &descriptorpb.FieldDescriptorProto{
			Name: proto.String("wheelchair_accessible"), JsonName: proto.String("wheelchairAccessible"), Number: proto.Int32(4),
			Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_ENUM.Enum(),
			TypeName: proto.String("." + file.GetPackage() + ".VehicleDescriptor.WheelchairAccessible")})
	}
	d, err := protodesc.NewFile(file, nil)
	if err != nil {
		return nil, err
	}
	return d.Messages().ByName("FeedMessage"), nil
})

// FGC occasionally sends PHP diagnostics before a valid binary trip feed.
// Recognize only the observed complete warning lines at byte zero. Keep the
// original capture intact. Never scan arbitrary bytes for a plausible header.
var fgcWarning = regexp.MustCompile(`^<br />\n<b>Warning</b>:  (?:Undefined property: stdClass::\$trip|Cannot modify header information - headers already sent by \(output started at /[a-zA-Z0-9_./-]+/TripUpdates\.php:[0-9]+\)) in <b>/[a-zA-Z0-9_./-]+/TripUpdates\.php</b> on line <b>[0-9]+</b><br />\n`)

func decodeRT(b []byte, encoding string, spec RTFeed) ([]map[string]any, *RTInfo, error) {
	bad := fail("schema_changed", "invalid GTFS-RT feed or unexpected entity type")
	if len(b) > 2<<20 {
		return nil, nil, fail("budget_exceeded", "realtime feed exceeds 2 MiB")
	}
	warnings, prefix := 0, 0
	if encoding == "protobuf" && spec.Portal == "fgc" && spec.Kind == "trip_updates" && bytes.HasPrefix(b, []byte("<br />")) {
		for warnings < 32 {
			line := fgcWarning.Find(b[:min(8192-prefix, len(b))])
			if len(line) == 0 {
				break
			}
			b = b[len(line):]
			prefix += len(line)
			warnings++
		}
		if warnings == 0 || len(b) == 0 || b[0] != 0x0a {
			return nil, nil, bad
		}
	}
	if encoding == "json" {
		d, err := renfeJSONDescriptor()
		if err != nil || d == nil || !tabular.UniqueJSON(b) {
			return nil, nil, bad
		}
		msg := dynamicpb.NewMessage(d)
		if (protojson.UnmarshalOptions{RecursionLimit: 32}).Unmarshal(b, msg) != nil {
			return nil, nil, bad
		}
		b, err = proto.Marshal(msg)
		if err != nil {
			return nil, nil, bad
		}
	} else if encoding != "protobuf" {
		return nil, nil, bad
	}
	var feed gtfs.FeedMessage
	if (proto.UnmarshalOptions{RecursionLimit: 32}).Unmarshal(b, &feed) != nil || feed.Header == nil {
		return nil, nil, bad
	}
	h := feed.Header
	if h.GetGtfsRealtimeVersion() != "2.0" && h.GetGtfsRealtimeVersion() != "1.0" {
		return nil, nil, bad
	}
	if h.GetIncrementality() != gtfs.FeedHeader_FULL_DATASET {
		return nil, nil, fail("unsupported_format", "differential GTFS-RT feeds require a baseline")
	}
	if len(feed.Entity) > 10000 {
		return nil, nil, fail("budget_exceeded", "too many realtime entities")
	}
	info := &RTInfo{Kind: spec.Kind, Service: spec.Service, Encoding: encoding, Version: h.GetGtfsRealtimeVersion(), Entities: len(feed.Entity), Threshold: 90}
	info.PublisherWarnings, info.PrefixBytes = warnings, prefix
	if spec.Kind == "alerts" {
		info.Threshold = 600
	}
	if h.Timestamp != nil {
		stamp, err := rtInstant(h.Timestamp)
		if err != nil {
			return nil, nil, err
		}
		info.Timestamp = stamp.(string)
	}
	seen := map[string]bool{}
	for _, e := range feed.Entity {
		if e == nil || strings.TrimSpace(e.GetId()) == "" || e.GetIsDeleted() ||
			(e.Vehicle != nil) != (spec.Kind == "vehicle_positions") || (e.TripUpdate != nil) != (spec.Kind == "trip_updates") || (e.Alert != nil) != (spec.Kind == "alerts") {
			return nil, nil, bad
		}
		if seen[e.GetId()] {
			info.DuplicateIDs++
		}
		seen[e.GetId()] = true
		var ts *uint64
		switch {
		case e.Vehicle != nil:
			ts = e.Vehicle.Timestamp
		case e.TripUpdate != nil:
			ts = e.TripUpdate.Timestamp
		default:
			continue
		}
		if ts == nil {
			info.MissingTimestamp++
		} else {
			info.times = append(info.times, *ts)
		}
	}
	rows, err := rtRows(spec.Kind, feed.Entity)
	if err != nil {
		return nil, nil, err
	}
	if spec.Kind == "vehicle_positions" {
		for _, r := range rows {
			if r["latitude"] == nil {
				info.MissingPosition++
			}
		}
	}
	info.Rows = len(rows)
	return rows, info, nil
}
