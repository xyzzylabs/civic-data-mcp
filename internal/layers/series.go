package layers

import (
	"math"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// The monthly indexes already encode source exclusions and quality rules.
// Retain each native observation unit when aggregating into longer windows.
func (a *accumulator) series(s source) error {
	m, b, err := snapshot.LoadIndex(a.root, s.ID)
	if err != nil {
		return err
	}
	if m.Timezone != zone {
		return incompatible("expected Europe/Madrid for monthly series")
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, zone)
	if err != nil {
		return err
	}
	switch s.kind {
	case "noise":
		if err := a.checkLocations("equipment", m.DeclaredMonth); err != nil {
			return err
		}
		_, hours, err := snapshot.DecodeHours(m, b)
		if err != nil {
			return err
		}
		return a.monitors(start, hours, m.Transform)
	case "bicing":
		if err := a.checkLocations("positions", m.DeclaredMonth); err != nil {
			return err
		}
		status, err := bicing.DecodeStatus(m, b)
		if err != nil {
			return err
		}
		return a.bikes(start, end, status)
	case "xema", "dispensari", "daily", "power":
		return a.weatherSeries(s.kind, start, end, m, b)
	}
	return fail("unsupported_edition", "unknown monthly series")
}

func (a *accumulator) checkLocations(kind, month string) error {
	i, ok := a.refs[kind]
	if ok && a.sources[i].Source.DeclaredMonth != month {
		return incompatible("select " + kind + " for the same month as the observations")
	}
	if a.area.Active() {
		if !ok {
			return incompatible("supply " + kind + " for an area filter")
		}
		a.Scope = "area"
	}
	return nil
}

func (a *accumulator) monitors(start time.Time, hours []snapshot.Hour, transform string) error {
	a.Rule = "Records and exclusions count reporting monitor-hours. Spatial matching uses installation dates, including boundary dates whose times are unknown."
	if transform != snapshot.Transform {
		a.Rule += " Minute rows include repeated keys."
	}
	if transform == snapshot.EnergyTransform {
		a.Rule += " Complete hours have a computed LAeq."
	}
	for i, h := range hours {
		t := start.Add(time.Duration(i) * time.Hour)
		end := t.Add(time.Hour)
		if !a.overlap(t, end) {
			a.OutOfTime += len(h.IDs)
			continue
		}
		for _, id := range h.IDs {
			boundary := false
			if a.area.Active() {
				p, ok := a.data.equipment.At(id, t)
				if !ok {
					a.Unlocated++
					continue
				}
				if !a.area.Contains(p.Lat, p.Lon) {
					a.Outside++
					continue
				}
				boundary = p.Boundary
			}
			level := h.Levels[id]
			if transform != snapshot.Transform && (level.Rows <= 0 || level.Min > level.Max) {
				return fail("schema_changed", "invalid monitor-hour levels")
			}
			laeq, complete := h.LAeq[id]
			a.record(t, end, func(c *Cell) {
				if boundary {
					c.add("boundary_monitor_hours", 1)
				}
				if transform != snapshot.Transform {
					c.add("minute_rows", int64(level.Rows))
					c.observe("minute_db", level.Min)
					c.observe("minute_db", level.Max)
				}
				if transform == snapshot.EnergyTransform && complete {
					c.add("complete_monitor_hours", 1)
					c.observe("hourly_laeq_db", laeq)
				}
			})
		}
	}
	return nil
}

type stationHour struct {
	updates, fresh int64
	bikes          int16
}

func (h *stationHour) add(v bicing.Observation) {
	h.updates++
	if v.Fresh() {
		h.fresh++
		h.bikes = v.Bikes
	}
}

func (h stationHour) measure(c *Cell) {
	c.add("status_updates", h.updates)
	c.add("fresh_updates", h.fresh)
	if h.fresh == 0 {
		return
	}
	c.add("fresh_station_hours", 1)
	if h.bikes < 0 {
		c.add("missing_bike_station_hours", 1)
		return
	}
	c.add("known_bike_station_hours", 1)
	c.add("bikes_sum", int64(h.bikes))
	c.observe("bikes_per_station_hour", float64(h.bikes))
	if h.bikes == 0 {
		c.add("empty_station_hours", 1)
	}
}

func (a *accumulator) bikes(start, end time.Time, status *bicing.Status) error {
	a.Rule = "Records count reporting station-hours. Exclusions count updates. Spatial matching uses the latest eligible position as of each update. Sum only known latest fresh inventories per station-hour, including zero. These are stock observations."
	from, until := max(start.Unix(), a.edges[0].Unix()), min(end.Unix(), a.edges[len(a.edges)-1].Unix())
	for i, h := range status.Hours {
		t := start.Unix() + int64(i)*3600
		if t < from || t >= until {
			a.OutOfTime += h.Counts.Rows
		}
	}
	for id := range status.Series {
		var bucket int64
		var h stationHour
		flush := func() {
			if h.updates == 0 {
				return
			}
			t := time.Unix(bucket, 0).In(a.loc)
			a.record(t, t.Add(time.Hour), h.measure)
			h = stationHour{}
		}
		// Visit walks in update order. Apply the area before selecting the
		// latest fresh update so an inventory never follows a later move.
		err := status.Visit(id, from, until, func(v bicing.Observation) {
			at := int64(v.Updated)
			if a.area.Active() {
				p, _, ok := a.data.positions.At(id, at)
				if !ok {
					a.Unlocated++
					return
				}
				if !a.area.Contains(p.Lat, p.Lon) {
					a.Outside++
					return
				}
			}
			if next := at - at%3600; next != bucket {
				flush()
				bucket = next
			}
			h.add(v)
		})
		if err != nil {
			return err
		}
		flush()
	}
	return nil
}

func (a *accumulator) weatherLocation(kind string) (int, error) {
	if kind == "power" {
		if a.area.Active() || a.q.PairRadius > 0 {
			a.Scope = "time_only"
		}
		return inside, nil
	}
	if kind == "xema" && a.has("variables") && (a.data.variables["32"] != "°C" || a.data.variables["35"] != "mm") {
		return noPoint, incompatible("XEMA requires variables 32 (°C) and 35 (mm)")
	}
	if !a.area.Active() {
		return inside, nil
	}
	if kind != "dispensari" && (a.has("stations") || a.has("xema-stations")) {
		a.Scope = "area"
		return a.data.stations[a.q.Station], nil
	}
	if !a.q.Context {
		return noPoint, incompatible("supply weather station coordinates for XEMA or daily data, or enable include_context for time-only weather")
	}
	a.Scope = "time_only"
	return inside, nil
}

// Preserve the source's native precipitation precision. Port totals are
// sums of thousandths, POWER hundredths and XEMA tenths. Convert back to
// fixed-point integers once per hour before adding across hours.
func addWeather(c *Cell, h weather.Hour, kind string) {
	if h.TemperatureC != nil {
		c.add("temperature_hours", 1)
		c.observe("temperature_c", *h.TemperatureC)
	}
	if h.PrecipitationMM == nil {
		return
	}
	c.add("precipitation_hours", 1)
	c.observe("precipitation_mm", *h.PrecipitationMM)
	if h.TemperatureC != nil {
		c.add("complete_hours", 1)
	}
	if *h.PrecipitationMM > 0 {
		c.add("positive_precipitation_hours", 1)
	} else {
		c.add("zero_precipitation_hours", 1)
	}
	switch kind {
	case "power":
		c.add("precipitation_hundredths_mm", int64(math.Round(*h.PrecipitationMM*100)))
	case "dispensari":
		c.add("precipitation_thousandths_mm", int64(math.Round(*h.PrecipitationMM*1000)))
	default:
		c.add("precipitation_tenths_mm", int64(math.Round(*h.PrecipitationMM*10)))
	}
}

func (a *accumulator) weatherSeries(kind string, start, end time.Time, m snapshot.Manifest, b []byte) error {
	location, err := a.weatherLocation(kind)
	if err != nil {
		return err
	}
	var hour func(time.Time) weather.Hour
	var daily *weather.DailyIndex
	switch kind {
	case "daily":
		daily, err = weather.DecodeDaily(m, b)
		a.Rule += " Records and exclusions count dates with TM, PPT or both."
	case "power":
		idx, e := weather.DecodePower(m, b)
		if e != nil {
			return e
		}
		hour = idx.At
		a.Rule += " UTC hour-start labels. Each numeric hourly rate in mm/hour contributes the corresponding one-hour amount in mm, summed in hundredths."
	case "dispensari":
		idx, e := weather.DecodePort(m, b)
		if e != nil {
			return e
		}
		hour = idx.At
	case "xema":
		idx, e := weather.Decode(m, b)
		if e != nil {
			return e
		}
		hour = func(t time.Time) weather.Hour { return idx.At(a.q.Station, t) }
	}
	if err != nil {
		return err
	}
	if hour != nil {
		a.Rule += " Records and exclusions count hours with at least one usable variable. Complete hours require both. Missing precipitation never counts as dry."
	}
	for t := start; t.Before(end); t = next(t, a.Grain) {
		var measure func(*Cell)
		if daily != nil {
			d := daily.Day(a.q.Station, t.Format(time.DateOnly))
			if d.TM == nil && d.PPT == nil {
				continue
			}
			measure = func(c *Cell) {
				if d.TM != nil {
					c.add("tm_days", 1)
					c.observe("tm", *d.TM)
				}
				if d.PPT != nil {
					c.add("ppt_days", 1)
					c.observe("ppt", *d.PPT)
				}
				if d.TM != nil && d.PPT != nil {
					c.add("complete_days", 1)
				}
			}
		} else {
			h := hour(t)
			if h.TemperatureC == nil && h.PrecipitationMM == nil {
				continue
			}
			measure = func(c *Cell) { addWeather(c, h, kind) }
		}
		to := next(t, a.Grain)
		switch {
		case !a.overlap(t, to):
			a.OutOfTime++
		case location == outside:
			a.Outside++
		case location == noPoint:
			a.Unlocated++
		default:
			a.record(t, to, measure)
		}
	}
	return nil
}
