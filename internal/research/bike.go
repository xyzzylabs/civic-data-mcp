package research

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/seven"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type bikeSite struct {
	lat, lon float64
	capacity int
}
type bikeTick struct {
	at, version uint32
}
type bikePoll struct {
	at, reported uint32
	stock        int16
	service      bool
}

func (p bikePoll) fresh() bool {
	return p.service && p.reported > 0 && p.reported <= p.at && p.at-p.reported <= bicing.MaxAge
}

type bikeStation struct {
	sites    []bikeSite
	metadata []bikeTick
	polls    []bikePoll
	row      []byte
	clock    int
}
type bikeMonth struct {
	start, end uint32
	stations   map[string]*bikeStation
	ticks      map[uint32]bool
	excluded   map[string]int
}

func bikeErr(code, msg string) error { return &snapshot.Error{Code: code, Message: msg} }

// Bikes reads a pair of operator-verified archives. Capacity is part of the
// historical as-of join. The ordinary location index omits capacity, so this
// computation must start from the original metadata.
func Bikes(ctx context.Context, statusPath, infoPath string, start, end time.Time) (Channel, error) {
	if !start.Before(end) || end.Sub(start) > 745*time.Hour || end.Sub(start)%time.Hour != 0 || start.Unix() < 1 || end.Unix() > math.MaxUint32 {
		return Channel{}, bikeErr("invalid_request", "invalid Bicing month")
	}
	m := &bikeMonth{uint32(start.Unix()), uint32(end.Unix()), map[string]*bikeStation{}, map[uint32]bool{}, map[string]int{}}
	for _, p := range []struct {
		path string
		info bool
	}{{infoPath, true}, {statusPath, false}} {
		if err := ctx.Err(); err != nil {
			return Channel{}, err
		}
		err := m.read(ctx, p.path, p.info)
		if err != nil {
			return Channel{}, err
		}
	}
	return m.finish(ctx)
}

func (m *bikeMonth) read(ctx context.Context, path string, info bool) error {
	f, err := os.Open(path)
	if err != nil {
		return bikeErr("missing_file", "missing Bicing archive")
	}
	defer f.Close()
	member := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)) + ".csv"
	_, err = seven.Read(f, member, func(r io.Reader) error { return m.scan(ctx, r, info) })
	return err
}

func bikeMissing(s string) bool { return s == "" || s == "NA" }
func bikeClock(s string) (uint32, error) {
	t, err := strconv.ParseUint(s, 10, 32)
	if err != nil || t > 4102444800 {
		return 0, bikeErr("schema_changed", "invalid Bicing Unix seconds")
	}
	return uint32(t), nil
}

// Metadata layouts changed column order during 2024. Resolve fields only
// by unique, exact names and reject malformed record widths.
func (m *bikeMonth) scan(ctx context.Context, r io.Reader, info bool) error {
	lines := bufio.NewScanner(r)
	lines.Buffer(make([]byte, 16<<10), 16<<10)
	var input bytes.Reader
	dec := csv.NewReader(&input)
	dec.ReuseRecord = true
	var station, updated, a, b, c int
	prefix := "status_"
	required := []string{"station_id", "last_updated", "last_reported", "num_bikes_available", "status"}
	if info {
		prefix = "info_"
		required = []string{"station_id", "last_updated", "lat", "lon", "capacity"}
	}
	valid := 0
	for line := 1; lines.Scan(); line++ {
		if line > 8000001 {
			return bikeErr("budget_exceeded", "too many Bicing rows")
		}
		if line%4096 == 1 && ctx.Err() != nil {
			return ctx.Err()
		}
		raw := lines.Bytes()
		if line == 1 {
			raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
		}
		// Most information rows differ only in their 10-digit update clock.
		// Reuse a validated row only on an exact byte match outside the
		// clock field located by csv.Reader. All other rows are reparsed.
		if info && line > 1 && station == 0 {
			if delim := bytes.IndexByte(raw, ','); delim > 0 {
				s := m.stations[string(raw[:delim])]
				if s != nil && len(s.row) > 0 && len(s.row) == len(raw) &&
					bytes.Equal(raw[:s.clock], s.row[:s.clock]) && bytes.Equal(raw[s.clock+10:], s.row[s.clock+10:]) {
					at, err := bikeClock(string(raw[s.clock : s.clock+10]))
					if err != nil {
						return err
					}
					if at < m.start || at >= m.end {
						m.excluded["info_outside_month"]++
						continue
					}
					if len(s.metadata) >= 50000 {
						return bikeErr("budget_exceeded", "too many rows for one Bicing station")
					}
					m.ticks[at] = true
					if len(m.ticks) > 100000 {
						return bikeErr("budget_exceeded", "too many Bicing metadata ticks")
					}
					s.metadata = append(s.metadata, bikeTick{at, uint32(len(s.sites) - 1)})
					valid++
					continue
				}
			}
		}
		if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
			return bikeErr("schema_changed", "invalid Bicing CSV encoding")
		}
		input.Reset(raw)
		row, err := dec.Read()
		if err != nil {
			return bikeErr("schema_changed", fmt.Sprintf("invalid Bicing record at line %d", line))
		}
		if line == 1 {
			if len(row) > 64 {
				return bikeErr("schema_changed", "too many Bicing columns")
			}
			seen := map[string]bool{}
			for _, key := range row {
				if key == "" || seen[key] {
					return bikeErr("schema_changed", "invalid Bicing header")
				}
				seen[key] = true
			}
			for i, dst := range []*int{&station, &updated, &a, &b, &c} {
				*dst = slices.Index(row, required[i])
				if *dst < 0 {
					return bikeErr("schema_changed", "missing Bicing column "+required[i])
				}
			}
			continue
		}
		id := row[station]
		if bikeMissing(id) || bikeMissing(row[updated]) {
			m.excluded[prefix+"unkeyed"]++
			continue
		}
		at, err := bikeClock(row[updated])
		if err != nil {
			return err
		}
		if at < m.start || at >= m.end {
			m.excluded[prefix+"outside_month"]++
			continue
		}
		s := m.stations[id]
		if s == nil {
			v, err := strconv.ParseUint(id, 10, 32)
			if err != nil || strconv.FormatUint(v, 10) != id {
				return bikeErr("schema_changed", "invalid Bicing station ID")
			}
			if len(m.stations) >= 2048 {
				return bikeErr("budget_exceeded", "too many Bicing stations")
			}
			s = &bikeStation{}
			m.stations[strings.Clone(id)] = s
		}
		if len(s.polls) >= 50000 || len(s.metadata) >= 50000 {
			return bikeErr("budget_exceeded", "too many rows for one Bicing station")
		}
		valid++
		if info {
			m.ticks[at] = true
			if len(m.ticks) > 100000 {
				return bikeErr("budget_exceeded", "too many Bicing metadata ticks")
			}
			lat, e1 := strconv.ParseFloat(row[a], 64)
			lon, e2 := strconv.ParseFloat(row[b], 64)
			if e1 != nil || e2 != nil || !(lat > 41 && lat < 42 && lon > 2 && lon < 3) || strings.ContainsAny(row[a], "_xX") || strings.ContainsAny(row[b], "_xX") {
				m.excluded["info_invalid_coordinates"]++
				lat, lon = 0, 0
			}
			cap, e := strconv.ParseInt(row[c], 10, 16)
			if e != nil || cap <= 0 {
				m.excluded["info_invalid_capacity"]++
				cap = 0
			}
			s.row = s.row[:0]
			if lat != 0 && cap > 0 && len(row[updated]) == 10 && len(raw) < 1024 {
				_, col := dec.FieldPos(updated)
				if col > 0 && col-1+10 <= len(raw) && string(raw[col-1:col-1+10]) == row[updated] {
					s.clock = col - 1
					s.row = append(s.row, raw...)
				}
			}
			v := bikeSite{lat, lon, int(cap)}
			if len(s.sites) == 0 || s.sites[len(s.sites)-1] != v {
				s.sites = append(s.sites, v)
			}
			s.metadata = append(s.metadata, bikeTick{at, uint32(len(s.sites) - 1)})
			continue
		}
		p := bikePoll{at: at, stock: -1}
		switch row[c] {
		case "IN_SERVICE":
			p.service = true
		case "MAINTENANCE", "NOT_IN_SERVICE", "PLANNED", "NA", "":
		default:
			return bikeErr("schema_changed", "unknown Bicing service status")
		}
		if !bikeMissing(row[a]) {
			p.reported, err = bikeClock(row[a])
			if err != nil {
				return err
			}
		}
		if !bikeMissing(row[b]) {
			stock, err := strconv.ParseInt(row[b], 10, 16)
			if err != nil {
				return bikeErr("schema_changed", "invalid Bicing bike count")
			}
			p.stock = int16(stock)
		}
		switch {
		case !p.service:
			m.excluded["status_offline"]++
		case p.reported == 0:
			m.excluded["status_missing_report"]++
		case p.reported > p.at:
			m.excluded["status_future_report"]++
		case !p.fresh():
			m.excluded["status_stale"]++
		}
		s.polls = append(s.polls, p)
	}
	if lines.Err() != nil {
		return bikeErr("unsupported_format", "Bicing CSV read or line limit failure")
	}
	if valid == 0 {
		return bikeErr("outside_coverage", "no Bicing observations in month")
	}
	return nil
}

func (m *bikeMonth) finish(ctx context.Context) (Channel, error) {
	out := Channel{Hours: make([][]Reading, (m.end-m.start)/3600), Excluded: m.excluded,
		UnknownReason: "incomplete_bicing_roster"}
	ids := make([]string, 0, len(m.stations))
	for id := range m.stations {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	ticks := make([]uint32, 0, len(m.ticks))
	for t := range m.ticks {
		ticks = append(ticks, t)
	}
	slices.Sort(ticks)
	index := make(map[uint32]int, len(ticks))
	for i, at := range ticks {
		index[at] = i
	}
	timeline := make([]int, len(ticks))
	occupied := make([]bool, len(out.Hours))
	for _, id := range ids {
		if ctx.Err() != nil {
			return Channel{}, ctx.Err()
		}
		s := m.stations[id]
		clear(timeline)
		// 0 is an absent station, -1 marks an ambiguous metadata tick.
		// Never carry an old location through a missed or conflicting tick.
		for _, r := range s.metadata {
			i := index[r.at]
			switch old := timeline[i]; {
			case old == 0:
				timeline[i] = int(r.version) + 1
			case old > 0 && s.sites[old-1] == s.sites[r.version]:
				out.Excluded["info_duplicates"]++
			default:
				timeline[i] = -1
				out.Excluded["info_conflicts"]++
			}
		}
		slices.SortFunc(s.polls, func(a, b bikePoll) int {
			if a.at != b.at {
				return cmp.Compare(a.at, b.at)
			}
			if a.reported != b.reported {
				return cmp.Compare(a.reported, b.reported)
			}
			if a.stock != b.stock {
				return cmp.Compare(a.stock, b.stock)
			}
			if a.service == b.service {
				return 0
			}
			if a.service {
				return 1
			}
			return -1
		})
		if len(s.polls) > 0 {
			out.IDs++
		}
		pos, tick := 0, 0
		for h := range out.Hours {
			start := m.start + uint32(h)*3600
			limit := start + 3600
			lo, first := pos, tick
			for pos < len(s.polls) && s.polls[pos].at < limit {
				pos++
			}
			for tick < len(ticks) && ticks[tick] < limit {
				tick++
			}
			if first > 0 && (first >= tick || ticks[first] > start) && start-ticks[first-1] <= bicing.MaxAge {
				first--
			}
			if first == tick && lo == pos {
				continue
			}
			reading, exists := s.hour(id, s.polls[lo:pos], ticks[first:tick], timeline[first:tick], out.Excluded)
			if !exists {
				continue
			}
			if reading.Reports > 0 {
				occupied[h] = true
				out.IDHours++
				out.Rows += reading.Reports
			}
			if reading.Fresh > 0 {
				out.FreshIDHours++
				out.FreshRows += reading.Fresh
			}
			out.Hours[h] = append(out.Hours[h], reading)
		}
		delete(m.stations, id)
	}
	for _, ok := range occupied {
		if ok {
			out.Occupied++
		}
	}
	return out, nil
}

// Use update time for hourly membership. Each retained endpoint needs its
// own fresh report and a preceding, unambiguous station information tick.
// No interpolation across an outage or an unexplained move is allowed.
func (s *bikeStation) hour(id string, polls []bikePoll, ticks []uint32, timeline []int, excluded map[string]int) (Reading, bool) {
	r := Reading{ID: id, Reports: len(polls)}
	var base bikeSite
	var present, moved, resized, invalidLocation, invalidCapacity, conflicted bool
	for _, v := range timeline {
		if v == 0 {
			continue
		}
		present = true
		if v < 0 {
			conflicted = true
			continue
		}
		site := s.sites[v-1]
		if site.lat == 0 {
			invalidLocation = true
		}
		if site.capacity == 0 {
			invalidCapacity = true
		}
		if base.lat != 0 && site.lat != 0 && (base.lat != site.lat || base.lon != site.lon) {
			moved = true
		}
		if base.capacity != 0 && site.capacity != 0 && base.capacity != site.capacity {
			resized = true
		}
		base = site
	}
	if !present && len(polls) == 0 {
		return r, false
	}
	flag := func(name string) {
		if !slices.Contains(r.Flags, name) {
			r.Flags = append(r.Flags, name)
		}
	}
	if conflicted {
		flag("ambiguous_metadata")
	}
	if moved {
		flag("moved")
	}
	if resized {
		flag("capacity_changed")
	}
	if !present {
		flag("no_metadata")
	}
	if invalidLocation {
		flag("invalid_coordinates")
	}
	if invalidCapacity {
		flag("invalid_capacity")
	}
	if !moved && !invalidLocation && !conflicted {
		r.Lat, r.Lon = base.lat, base.lon
	}
	if !resized && !invalidCapacity && !conflicted {
		r.Capacity = base.capacity
	}
	r.Eligible = r.Lat != 0 && r.Capacity > 0
	var first, last bikePoll
	var interrupted, reject, service bool
	k := -1
	for i, p := range polls {
		if p.service {
			service = true
		}
		if p.fresh() {
			r.Fresh++
		}
		if i > 0 && polls[i-1].at == p.at {
			if polls[i-1] != p {
				excluded["status_conflicts"]++
				flag("conflicting_update")
				reject = true
			} else {
				excluded["status_duplicates"]++
			}
			continue
		}
		for k+1 < len(ticks) && ticks[k+1] <= p.at {
			k++
		}
		switch {
		case !p.service:
			flag("offline")
		case !p.fresh():
			flag("unusable_report_time")
		case k < 0 || p.at-ticks[k] > bicing.MaxAge || timeline[k] <= 0:
			flag("no_asof_metadata")
			excluded["status_without_asof_metadata"]++
		case !r.Eligible:
			continue
		case p.stock < 0 || int(p.stock) > r.Capacity:
			flag("invalid_stock")
			excluded["status_invalid_stock"]++
		default:
			if first.at == 0 {
				first = p
			} else {
				if interrupted || p.at-last.at > bicing.MaxAge {
					flag("outage")
					reject = true
				}
				if p.reported < last.reported || p.reported == last.reported && p.stock != last.stock {
					flag("conflicting_report")
					reject = true
				}
			}
			last = p
			continue
		}
		if first.at != 0 {
			interrupted = true
		}
	}
	if len(polls) == 0 {
		flag("no_reports")
		flag("activity_unknown")
	}
	if !service {
		r.Eligible = false
	}
	if first.at != 0 {
		r.FirstUnix, r.LastUnix = int64(first.at), int64(last.at)
	}
	// A 30 minute update span can represent a shorter run of device
	// reports. Require both spans and retain report age independently.
	if last.reported <= first.reported || last.reported-first.reported < 1800 || last.at-first.at < 1800 {
		flag("insufficient_span")
	} else if r.Eligible && !reject {
		value := math.Abs(float64(last.stock)-float64(first.stock)) / float64(r.Capacity)
		r.Value = &value
	}
	for _, name := range r.Flags {
		excluded["station_hours_"+name]++
	}
	return r, true
}
