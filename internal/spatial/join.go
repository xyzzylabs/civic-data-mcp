package spatial

import (
	"math"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type cell struct{ east, north int }

func square(p bicing.Run) cell {
	const k = 6371000 * math.Pi / 180 / 250
	return cell{int(math.Floor((p.Lon - 2) * k * math.Cos(41.4*math.Pi/180))), int(math.Floor((p.Lat - 41) * k))}
}

type flags byte

const (
	sound flags = 1 << iota
	bike
	fresh
)

func nearest(dst **Nearest, id string, d float64) {
	prev := *dst
	if prev == nil || d < prev.Meters || d == prev.Meters && id < prev.ID {
		*dst = &Nearest{id, d}
	}
}

func (l *layers) join(out *Spatial, first time.Time, stocks []map[string]int) error {
	q := out.Request
	center := bicing.Run{Lat: q.Lat, Lon: q.Lon}
	start, _, err := snapshot.Month(first.Format("2006-01"), q.Timezone)
	if err != nil {
		return err
	}
	index := int(first.Sub(start) / time.Hour)
	grid := make([]map[cell]flags, len(out.Rows))
	for i := range out.Rows {
		at := first.Add(time.Duration(i) * time.Hour)
		row := &out.Rows[i]
		row.Start = at.Format(time.RFC3339)
		grid[i] = map[cell]flags{}
		if l.noise != nil {
			row.Noise, err = l.noiseAt(at, l.noise[index+i], center, q.Radius, grid[i])
			if err != nil {
				return err
			}
		}
		if l.status != nil {
			row.Bicing = &BicingHour{}
		}
		if l.daily != nil {
			day := at.Format(time.DateOnly)
			if len(out.Daily) == 0 || out.Daily[len(out.Daily)-1].Date != day {
				out.Daily = append(out.Daily, l.daily.Day(q.Station, day))
			}
		}
		if l.power != nil {
			h := l.power.At(at)
			row.Weather = &h
		}
		if l.port != nil {
			h := l.port.At(at)
			row.Weather = &h
		}
		if l.weather != nil {
			h := l.weather.At(q.Station, at)
			row.Weather = &h
		}
	}
	if l.status == nil {
		return nil
	}
	if err := l.addStations(out, first, center, grid, stocks); err != nil {
		return err
	}
	for i := range out.Rows {
		row := &out.Rows[i]
		if row.Bicing.MissingBikes > 0 {
			row.Bicing.Bikes = nil
		}
		if row.Noise == nil {
			continue
		}
		both := row.Noise.Reporting > 0 && row.Bicing.Reporting > 0
		shared, freshShared := 0, 0
		for _, mask := range grid[i] {
			if mask&sound != 0 && mask&bike != 0 {
				shared++
			}
			if mask&sound != 0 && mask&fresh != 0 {
				freshShared++
			}
		}
		row.Both, row.SharedCells, row.FreshCells = &both, &shared, &freshShared
	}
	return nil
}

func (l *layers) noiseAt(at time.Time, h snapshot.Hour, center bicing.Run, radius float64, grid map[cell]flags) (*NoiseHour, error) {
	r := &NoiseHour{}
	if l.energy {
		r.CompleteIDs = new(int)
	}
	for id := range l.equipment.Installations {
		p, ok := l.equipment.At(id, at)
		if ok && center.Distance(bicing.Run{Lat: p.Lat, Lon: p.Lon}) <= radius {
			r.Eligible++
		}
	}
	for _, id := range h.IDs {
		p, ok := l.equipment.At(id, at)
		if !ok {
			r.Unlocated++
			continue
		}
		point := bicing.Run{Lat: p.Lat, Lon: p.Lon}
		d := center.Distance(point)
		if d > radius {
			r.Outside++
			continue
		}
		r.Reporting++
		if p.Boundary {
			r.Boundary++
		}
		nearest(&r.Nearest, id, d)
		if l.energy {
			db, complete := h.LAeq[id]
			if complete {
				(*r.CompleteIDs)++
			}
			if r.Nearest.ID == id {
				r.NearestLAeq = nil
				if complete {
					r.NearestLAeq = &db
				}
			}
		}
		grid[square(point)] |= sound
		if !l.levels {
			continue
		}
		x, ok := h.Levels[id]
		if !ok || x.Rows <= 0 || x.Min > x.Max {
			return nil, fail("schema_changed", "invalid per-monitor extrema")
		}
		if r.Levels == nil {
			r.Levels = &x
			continue
		}
		r.Levels.Min = min(r.Levels.Min, x.Min)
		r.Levels.Max = max(r.Levels.Max, x.Max)
		r.Levels.Rows += x.Rows
	}
	return r, nil
}

// Select once per station and hour after applying the as-of and distance
// tests to each update. An inventory cannot migrate to a later position.
func (l *layers) addStations(out *Spatial, first time.Time, center bicing.Run, grid []map[cell]flags, stocks []map[string]int) error {
	from := first.Unix()
	until := from + int64(len(out.Rows))*3600
	for id := range l.status.Series {
		runs := l.info.Stations[id]
		stable := out.Request.Policy == "stable"
		moved := false
		if stable {
			for _, p := range runs {
				if p.Distance(runs[0]) > 25 {
					moved = true
					break
				}
			}
		}
		lastHour, lastFresh := -1, -1
		var bikes int16
		accumulate := func() {
			if lastFresh < 0 {
				return
			}
			r := out.Rows[lastFresh].Bicing
			if bikes < 0 {
				r.MissingBikes++
				return
			}
			if r.Bikes == nil {
				r.Bikes = new(int)
			}
			*r.Bikes += int(bikes)
			// Comparisons can restrict each pair to the same reporting IDs.
			if stocks != nil {
				if stocks[lastFresh] == nil {
					stocks[lastFresh] = make(map[string]int)
				}
				stocks[lastFresh][id] = int(bikes)
			}
		}
		err := l.status.Visit(id, from, until, func(v bicing.Observation) {
			i := int((int64(v.Updated) - from) / 3600)
			r := out.Rows[i].Bicing
			if moved {
				r.Moved++
				return
			}
			if len(runs) == 0 {
				r.Unlocated++
				return
			}
			p := runs[0]
			if !stable {
				var ok bool
				p, _, ok = l.info.At(id, int64(v.Updated))
				if !ok {
					r.Unlocated++
					return
				}
			}
			d := center.Distance(p)
			if d > out.Request.Radius {
				r.Outside++
				return
			}
			r.Rows++
			if lastHour != i {
				r.Reporting++
				lastHour = i
			}
			nearest(&r.Nearest, id, d)
			c := square(p)
			grid[i][c] |= bike
			if !v.Fresh() {
				return
			}
			r.FreshRows++
			grid[i][c] |= fresh
			if lastFresh != i {
				accumulate()
				r.Fresh++
				lastFresh = i
			}
			bikes = v.Bikes
		})
		if err != nil {
			return err
		}
		accumulate()
	}
	return nil
}
