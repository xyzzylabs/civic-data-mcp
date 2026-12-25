package traffic

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/layers"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// Immutable once built. Keep two recent combinations of content IDs so
// paging TRAMS and ITINERARIS in parallel does not evict the other series.
// The cache never holds raw files, forecasts, paths or unchecked inputs.
type indexKey struct{ data, metadata, geometry, clock string }
type entry struct {
	key indexKey
	idx *monthIndex
}

type monthCache struct {
	sync.Mutex
	entries [2]entry
}

var months monthCache

func (c *monthCache) lookup(key indexKey) *monthIndex {
	c.Lock()
	defer c.Unlock()
	if c.entries[1].key == key {
		c.entries[0], c.entries[1] = c.entries[1], c.entries[0]
	}
	if c.entries[0].key == key {
		return c.entries[0].idx
	}
	return nil
}

func (c *monthCache) store(key indexKey, idx *monthIndex) {
	c.Lock()
	defer c.Unlock()
	if c.entries[0].key != key {
		c.entries[1] = c.entries[0]
		c.entries[0] = entry{key, idx}
	}
}

// A full CSV scan is bounded at 2.5 million rows. Each valid observation
// needs 12 bytes before slice spare capacity. The original YYYYMM prefix is
// constant across the edition. Only unambiguous rows enter these lists.
type observation struct {
	dayTime uint32 // DDhhmmss
	seconds int32
	hour    uint16
	code    byte // current state or availability, as an ASCII digit
}

type segment struct {
	rows     []observation
	excluded int
	current  bool
}

type monthIndex struct {
	segments map[string]*segment
	hours    []Counts
	summary  Counts
	excluded int
}

func newCounts(n int, states bool) []Counts {
	hours := make([]Counts, n)
	for i := range hours {
		hours[i] = counters(states)
	}
	return hours
}

func buildIndex(ctx context.Context, data source, start time.Time, n int, roads map[string]bool) (*monthIndex, error) {
	states := data.kind == "traffic"
	idx := &monthIndex{segments: map[string]*segment{}, hours: newCounts(n, states), summary: counters(states)}
	stampIndex, codeIndex, lastCode := 1, 2, byte('6')
	if !states {
		stampIndex, codeIndex, lastCode = 2, 1, '1'
	}
	var stamp string
	var hour int
	var dayTime uint64
	_, err := tabular.Visit(data.m, data.index, data.raw, func(row []string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := row[0]
		seg := idx.segments[id]
		if seg == nil {
			if !validID.MatchString(id) {
				return fail("schema_changed", "invalid road identifier")
			}
			if len(idx.segments) >= maxIDs {
				return fail("budget_exceeded", "too many road identifiers")
			}
			seg = &segment{}
			idx.segments[id] = seg
		}
		// Rows can move backwards. Reuse an hour only for identical labels.
		if stamp != row[stampIndex] {
			stamp = row[stampIndex]
			h, _, ok := layers.Period(data.kind, row, start.Location())
			hour = -1
			if ok {
				hour = int(h.Sub(start) / time.Hour)
				if hour < 0 || hour >= n {
					return fail("schema_changed", "timestamp outside edition")
				}
				// tabular.Visit already validated the timestamp and edition.
				dayTime, _ = strconv.ParseUint(stamp[6:], 10, 32)
			}
		}
		if hour < 0 {
			seg.excluded++
			idx.excluded++
			return nil
		}
		code := row[codeIndex]
		if len(code) != 1 || code[0] < '0' || code[0] > lastCode {
			return fail("schema_changed", "invalid current state or availability flag")
		}
		o := observation{dayTime: uint32(dayTime), hour: uint16(hour), code: code[0]}
		if !states {
			seconds, err := strconv.ParseInt(row[3], 10, 32)
			if err != nil {
				return fail("schema_changed", "invalid current travel seconds")
			}
			o.seconds = int32(seconds)
		}
		seg.rows = append(seg.rows, o)
		located := roads[id]
		if idx.hours[hour].add(o, stamp, located) {
			seg.current = true
		}
		idx.summary.add(o, stamp, located)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Check the complete edition even when the first query names one ID.
	for _, seg := range idx.segments {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		slices.SortFunc(seg.rows, func(a, b observation) int { return cmp.Compare(a.dayTime, b.dayTime) })
		for i := 1; i < len(seg.rows); i++ {
			if seg.rows[i-1].dayTime == seg.rows[i].dayTime {
				return nil, fail("schema_changed", "duplicate idTram and timestamp")
			}
		}
	}
	return idx, nil
}

// Never expose pointers into the shared aggregate cache.
func (c Counts) clone() Counts {
	if c.States != nil {
		s := *c.States
		c.States = &s
	}
	if c.Travel != nil {
		t := *c.Travel
		c.Travel = &t
	}
	return c
}

func (idx *monthIndex) page(ctx context.Context, r *Result, start time.Time, roads map[string]bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	q := r.Evidence.Request
	hours := idx.hours
	r.Summary = idx.summary.clone()
	r.ExcludedClockRows = idx.excluded
	if q.ID != "" {
		seg := idx.segments[q.ID]
		if seg == nil {
			return fail("outside_coverage", "id_tram not present in the selected month")
		}
		states := idx.summary.States != nil
		hours = newCounts(len(hours), states)
		r.Summary = counters(states)
		r.ExcludedClockRows = seg.excluded
		prefix := start.Format("200601")
		located := roads[q.ID]
		for _, o := range seg.rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			s := strconv.FormatUint(uint64(o.dayTime), 10)
			if len(s) == 7 {
				s = "0" + s
			}
			stamp := prefix + s
			hours[o.hour].add(o, stamp, located)
			r.Summary.add(o, stamp, located)
		}
	}
	for id, seg := range idx.segments {
		if q.ID != "" && q.ID != id {
			continue
		}
		r.IDs++
		if seg.current {
			r.CurrentIDs++
		}
		if r.Geometry != nil && !roads[id] {
			r.Geometry.MissingIDs = append(r.Geometry.MissingIDs, id)
		}
	}
	if r.Geometry != nil {
		slices.Sort(r.Geometry.MissingIDs)
	}
	label := func(i int) string { return start.Add(time.Duration(i) * time.Hour).Format(time.RFC3339) }
	for i, h := range hours {
		if h.Rows > 0 {
			r.ReportedHours++
		}
		if h.Current > 0 {
			r.CurrentHours++
			continue
		}
		reason := "no_rows"
		t := start.Add(time.Duration(i) * time.Hour)
		if h.Rows > 0 {
			reason = "no_current"
		} else if r.ExcludedClockRows > 0 && (t.Add(time.Hour).Hour() == t.Hour() || t.Add(-time.Hour).Hour() == t.Hour()) {
			// A repeated local label cannot be assigned to either instant.
			reason = "ambiguous_local_hour"
		}
		n := len(r.Gaps)
		if n > 0 && r.Gaps[n-1].Reason == reason && r.Gaps[n-1].End == label(i) {
			r.Gaps[n-1].End = label(i + 1)
		} else {
			r.Gaps = append(r.Gaps, Gap{label(i), label(i + 1), reason})
		}
	}
	r.MissingHours = r.ExpectedHours - r.CurrentHours
	stop := min(q.Offset+q.Limit, len(hours))
	for i := q.Offset; i < stop; i++ {
		r.Hours = append(r.Hours, Hour{label(i), hours[i].clone()})
	}
	if stop < len(hours) {
		r.Next = stop
	}
	return nil
}
