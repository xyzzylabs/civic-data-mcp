package rail

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Schedule is an in-memory index of one edition. Keep every identifier as
// originally spelled, including leading zeroes, after trimming CSV padding.
type Schedule struct {
	Stops                        map[string]Stop
	Routes                       map[string]Route
	Trips                        map[string]*Trip
	Timezone, StartDate, EndDate string
	StopTimes, TripsWithoutTimes int
	services                     map[string]*service
}

type Stop struct {
	Name, ParentID string
	Lat, Lon       *float64
}

type Route struct {
	ShortName, LongName string
}

type Trip struct {
	RouteID, ServiceID, Headsign, ShortName, DirectionID string
	Times                                                []StopTime
}

type StopTime struct {
	StopID             string
	Sequence           int
	Arrival, Departure int // Seconds since service-day origin, -1 if absent.
}

type staticFiles map[string]*zip.File

const maxStaticContents = 512 << 20

func openStatic(data []byte) (staticFiles, error) {
	if len(data) > 64<<20 || !bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		return nil, errors.New("expected a GTFS ZIP of at most 64 MiB")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) > 64 {
		return nil, errors.New("invalid or oversized GTFS ZIP directory")
	}
	files := make(staticFiles)
	var expanded uint64
	for _, f := range z.File {
		name := f.Name
		if len(name) > 96 || len(name) <= 4 || !strings.HasSuffix(name, ".txt") ||
			strings.Trim(name[:len(name)-4], "abcdefghijklmnopqrstuvwxyz0123456789_") != "" ||
			!f.Mode().IsRegular() || f.Flags&1 != 0 || files[name] != nil ||
			(f.Method != zip.Deflate && f.Method != zip.Store) {
			return nil, errors.New("unexpected, unsafe or duplicate GTFS member")
		}
		if f.UncompressedSize64 > maxStaticContents-expanded || f.CompressedSize64 > uint64(len(data)) {
			return nil, errors.New("GTFS contents exceed the size budget")
		}
		expanded += f.UncompressedSize64
		files[name] = f
	}
	// A frequency-based service needs additional trip-instance expansion.
	if files["frequencies.txt"] != nil {
		return nil, errors.New("frequency-based schedules are unsupported")
	}
	return files, nil
}

type staticRow struct {
	columns map[string]int
	values  []string
}

func (r staticRow) get(key string) string {
	if i, ok := r.columns[key]; ok {
		return r.values[i]
	}
	return ""
}

// Check cancellation while decompressing, including large optional shapes.
type staticReader struct {
	ctx context.Context
	io.Reader
}

func (r staticReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// Read to EOF to validate the CRC even for files outside the schedule index.
// The ZIP reader checks each entry's exact length. No member is extracted.
func readMember(ctx context.Context, f *zip.File, consume func(io.Reader) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := f.Open()
	if err != nil {
		return err
	}
	defer file.Close()
	part := &io.LimitedReader{R: staticReader{ctx, file}, N: int64(f.UncompressedSize64) + 1}
	h := crc32.NewIEEE()
	if err := consume(io.TeeReader(part, h)); err != nil {
		return err
	}
	if part.N != 1 || h.Sum32() != f.CRC32 {
		return errors.New("GTFS member checksum or length mismatch")
	}
	return nil
}

func (files staticFiles) scan(ctx context.Context, name, required string, maxRows int, visit func(staticRow) error) error {
	f := files[name]
	if f == nil {
		return fmt.Errorf("missing GTFS %s", name)
	}
	line := 1
	err := readMember(ctx, f, func(body io.Reader) error {
		br := bufio.NewReader(body)
		if prefix, _ := br.Peek(3); bytes.Equal(prefix, []byte("\xef\xbb\xbf")) {
			_, _ = br.Discard(3)
		}
		// Cap the CSV reader's read-ahead per record, including quoted fields.
		window := &io.LimitedReader{R: br, N: 64 << 10}
		r := csv.NewReader(window)
		r.ReuseRecord = true
		header, err := r.Read()
		if err != nil || window.N == 0 || len(header) > 100 {
			return errors.New("invalid GTFS CSV header")
		}
		cols := make(map[string]int, len(header))
		for i, field := range header {
			key := strings.TrimSpace(field)
			if _, dup := cols[key]; dup || key == "" || !utf8.ValidString(key) || strings.ContainsAny(key, "\x00\r\n") {
				return errors.New("invalid or duplicate field name")
			}
			cols[key] = i
		}
		for _, key := range strings.Fields(required) {
			if _, ok := cols[key]; !ok {
				return fmt.Errorf("missing %s column", key)
			}
		}
		for line = 2; ; line++ {
			window.N = 64 << 10
			row, err := r.Read()
			if window.N == 0 {
				return errors.New("oversized GTFS CSV record")
			}
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			if line > maxRows+1 {
				return errors.New("GTFS row limit exceeded")
			}
			for i, v := range row {
				if !utf8.ValidString(v) || strings.ContainsAny(v, "\x00\r\n") {
					return errors.New("invalid GTFS text")
				}
				row[i] = strings.TrimSpace(v)
			}
			if err := visit(staticRow{cols, row}); err != nil {
				return err
			}
		}
	})
	if err != nil {
		return fmt.Errorf("%s record %d: %w", name, line, err)
	}
	return nil
}

func parseSchedule(ctx context.Context, data []byte) (*Schedule, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	files, err := openStatic(data)
	if err != nil {
		return nil, err
	}
	s := &Schedule{Stops: make(map[string]Stop), Routes: make(map[string]Route), Trips: make(map[string]*Trip)}
	err = files.scan(ctx, "agency.txt", "agency_timezone", 256, func(row staticRow) error {
		s.Timezone = row.get("agency_timezone")
		if s.Timezone != "Europe/Madrid" {
			return errors.New("expected Europe/Madrid agency time")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.Timezone == "" {
		return nil, errors.New("missing GTFS agency")
	}
	if err = s.calendar(ctx, files); err != nil {
		return nil, err
	}
	err = files.scan(ctx, "routes.txt", "route_id", 50000, func(row staticRow) error {
		id := row.get("route_id")
		route := Route{row.get("route_short_name"), row.get("route_long_name")}
		if _, ok := s.Routes[id]; ok || id == "" || (route.ShortName == "" && route.LongName == "") {
			return errors.New("missing or duplicate route ID or missing route name")
		}
		s.Routes[id] = route
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Intern stop IDs. Otherwise each stop time can retain an entire padded
	// CSV record in memory for the lifetime of the schedule.
	stops := make(map[string]string)
	err = files.scan(ctx, "stops.txt", "stop_id stop_name stop_lat stop_lon", 100000, func(row staticRow) error {
		id := row.get("stop_id")
		stop := Stop{Name: row.get("stop_name"), ParentID: row.get("parent_station")}
		if id == "" || stops[id] != "" || stop.Name == "" {
			return errors.New("missing or duplicate stop ID or missing stop name")
		}
		lat, lon := row.get("stop_lat"), row.get("stop_lon")
		if lat != "" || lon != "" {
			y, e1 := strconv.ParseFloat(lat, 64)
			x, e2 := strconv.ParseFloat(lon, 64)
			if e1 != nil || e2 != nil || math.IsNaN(x) || math.IsNaN(y) || math.Abs(y) > 90 || math.Abs(x) > 180 {
				return errors.New("invalid stop coordinates")
			}
			stop.Lat, stop.Lon = &y, &x
		}
		s.Stops[id] = stop
		stops[id] = id
		return nil
	})
	if err != nil {
		return nil, err
	}
	for id, stop := range s.Stops {
		// A boarding area may point at a platform that belongs to a station.
		// A longer chain or a cycle cannot represent a valid station hierarchy.
		for depth, p := 0, stop.ParentID; p != ""; depth, p = depth+1, s.Stops[p].ParentID {
			if depth >= 2 || p == id || stops[p] == "" {
				return nil, errors.New("invalid parent station")
			}
		}
	}
	err = files.scan(ctx, "trips.txt", "trip_id service_id route_id", 500000, func(row staticRow) error {
		id := row.get("trip_id")
		t := &Trip{
			RouteID: row.get("route_id"), ServiceID: row.get("service_id"),
			Headsign: row.get("trip_headsign"), ShortName: row.get("trip_short_name"),
			DirectionID: row.get("direction_id"),
		}
		if id == "" || s.Trips[id] != nil {
			return errors.New("invalid or duplicate trip ID")
		}
		if _, ok := s.Routes[t.RouteID]; !ok {
			return errors.New("unknown trip route")
		}
		if s.services[t.ServiceID] == nil {
			return errors.New("unknown trip service")
		}
		if t.DirectionID != "" && t.DirectionID != "0" && t.DirectionID != "1" {
			return errors.New("invalid trip direction")
		}
		s.Trips[id] = t
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = files.scan(ctx, "stop_times.txt", "trip_id stop_id stop_sequence arrival_time departure_time", 4000000, func(row staticRow) error {
		t := s.Trips[row.get("trip_id")]
		id := stops[row.get("stop_id")]
		if t == nil || id == "" {
			return errors.New("unknown trip or stop in schedule")
		}
		if len(t.Times) >= 65536 {
			return errors.New("excessive stops per trip")
		}
		seq, err := strconv.ParseUint(row.get("stop_sequence"), 10, 31)
		if err != nil {
			return errors.New("invalid stop sequence")
		}
		arrival, okA := staticClock(row.get("arrival_time"))
		departure, okD := staticClock(row.get("departure_time"))
		if !okA || !okD {
			return errors.New("invalid service clock time")
		}
		t.Times = append(t.Times, StopTime{id, int(seq), arrival, departure})
		s.StopTimes++
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.StopTimes == 0 {
		return nil, errors.New("empty GTFS stop times")
	}
	for _, t := range s.Trips {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(t.Times) == 0 {
			s.TripsWithoutTimes++
			continue
		}
		slices.SortFunc(t.Times, func(a, b StopTime) int { return cmp.Compare(a.Sequence, b.Sequence) })
		last, clock := -1, -1
		for _, st := range t.Times {
			if last == st.Sequence {
				return nil, errors.New("duplicate stop sequence")
			}
			last = st.Sequence
			for _, sec := range []int{st.Arrival, st.Departure} {
				if sec < 0 {
					continue
				}
				if sec < clock {
					return nil, errors.New("decreasing trip times")
				}
				clock = sec
			}
		}
	}
	for name, f := range files {
		switch name {
		case "agency.txt", "calendar.txt", "calendar_dates.txt", "routes.txt", "stops.txt", "trips.txt", "stop_times.txt":
			continue
		}
		if err = readMember(ctx, f, func(body io.Reader) error { _, err := io.Copy(io.Discard, body); return err }); err != nil {
			return nil, err
		}
	}
	return s, ctx.Err()
}

// GTFS accepts H:MM:SS and HH:MM:SS, including hours beyond midnight.
func staticClock(v string) (int, bool) {
	if v == "" {
		return -1, true
	}
	n := len(v)
	if (n != 7 && n != 8) || v[n-6] != ':' || v[n-3] != ':' {
		return 0, false
	}
	for i := 0; i < n; i++ {
		if i != n-6 && i != n-3 && (v[i] < '0' || v[i] > '9') {
			return 0, false
		}
	}
	h, _ := strconv.Atoi(v[:n-6])
	m, _ := strconv.Atoi(v[n-5 : n-3])
	s, _ := strconv.Atoi(v[n-2:])
	return h*3600 + m*60 + s, m < 60 && s < 60
}
