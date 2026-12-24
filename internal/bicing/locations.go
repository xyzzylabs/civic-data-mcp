package bicing

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

type point struct {
	Time     int64
	Lat, Lon float64
}

func coordinate(row []string, t int64) point {
	if strings.ContainsAny(row[3], "_xX") || strings.ContainsAny(row[4], "_xX") {
		return point{Time: t}
	}
	lat, a := strconv.ParseFloat(row[3], 64)
	lon, b := strconv.ParseFloat(row[4], 64)
	p := point{t, lat, lon}
	if a != nil || b != nil || !p.valid() {
		return point{Time: t}
	}
	return p
}

func (p point) valid() bool { return p.Lat > 41 && p.Lat < 42 && p.Lon > 2 && p.Lon < 3 }

// Run spans consecutive observed metadata ticks with the same position.
// Both tick indexes are inclusive. No assertion about a physical move time.
type Run struct {
	First int     `json:"first"`
	Last  int     `json:"last"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
}
type Locations struct {
	Ticks    []int64          `json:"ticks"`
	Stations map[string][]Run `json:"stations"`
}

func (r Run) Distance(other Run) float64 {
	const rad = math.Pi / 180
	x := (r.Lon - other.Lon) * rad * math.Cos((r.Lat+other.Lat)*rad/2)
	return 6371000 * math.Hypot(x, (r.Lat-other.Lat)*rad)
}

func locationIndex(positions map[string][]point, m *snapshot.Manifest) (*Locations, error) {
	tickIndex := map[int64]int{}
	for _, rows := range positions {
		for _, p := range rows {
			tickIndex[p.Time] = 0
			if len(tickIndex) > 100000 {
				return nil, fail("budget_exceeded", "too many metadata updates")
			}
		}
	}
	l := &Locations{Stations: map[string][]Run{}}
	for t := range tickIndex {
		l.Ticks = append(l.Ticks, t)
	}
	slices.Sort(l.Ticks)
	for i, t := range l.Ticks {
		tickIndex[t] = i
	}
	total := 0
	for id, rows := range positions {
		slices.SortFunc(rows, func(a, b point) int { return cmp.Compare(a.Time, b.Time) })
		var runs []Run
		for i, p := range rows {
			if i > 0 && p.Time == rows[i-1].Time && p != rows[i-1] {
				return nil, fail("ambiguous_edition", "conflicting station coordinates at one update")
			}
			if !p.valid() {
				continue
			}
			m.Counts.Rows++
			if i > 0 && p == rows[i-1] {
				m.Counts.DuplicateRows++
				continue
			}
			tick := tickIndex[p.Time]
			if len(runs) > 0 {
				prev := &runs[len(runs)-1]
				if prev.Last+1 == tick && p.Time-l.Ticks[prev.Last] <= MaxAge && prev.Lat == p.Lat && prev.Lon == p.Lon {
					prev.Last = tick
					continue
				}
			}
			total++
			if total > 250000 {
				return nil, fail("budget_exceeded", "too many coordinate runs")
			}
			runs = append(runs, Run{tick, tick, p.Lat, p.Lon})
		}
		if len(runs) > 0 {
			l.Stations[id] = runs
		}
		delete(positions, id)
	}
	return l, nil
}

func DecodeLocations(m snapshot.Manifest, b []byte) (*Locations, error) {
	if m.Transform != LocationVersion {
		return nil, fail("unsupported_edition", "expected a Bicing station information snapshot")
	}
	var l Locations
	if json.Unmarshal(b, &l) != nil || len(l.Ticks) == 0 || !slices.IsSorted(l.Ticks) {
		return nil, fail("schema_changed", "invalid metadata timeline")
	}
	for _, runs := range l.Stations {
		last := -1
		for _, r := range runs {
			if r.First <= last || r.Last < r.First || r.Last >= len(l.Ticks) {
				return nil, fail("schema_changed", "invalid position interval")
			}
			last = r.Last
		}
	}
	return &l, nil
}

// At never looks ahead or carries a coordinate through a missed station tick.
func (l *Locations) At(id string, t int64) (Run, int64, bool) {
	tick := sort.Search(len(l.Ticks), func(i int) bool { return l.Ticks[i] > t }) - 1
	if tick < 0 || t-l.Ticks[tick] > MaxAge {
		return Run{}, 0, false
	}
	runs := l.Stations[id]
	i := sort.Search(len(runs), func(i int) bool { return runs[i].Last >= tick })
	if i < len(runs) && runs[i].First <= tick {
		return runs[i], l.Ticks[tick], true
	}
	return Run{}, 0, false
}
