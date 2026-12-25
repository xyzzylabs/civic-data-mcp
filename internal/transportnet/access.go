package transportnet

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"
	"strings"
)

type Collection struct {
	Type     string    `json:"type"`
	Features []Feature `json:"features"`
	Matched  int       `json:"matched"`
}
type Feature struct {
	Type       string         `json:"type"`
	ID         string         `json:"id"`
	Geometry   Geometry       `json:"geometry"`
	Properties map[string]any `json:"properties"`
}
type Geometry struct {
	Type        string `json:"type"`
	Coordinates any    `json:"coordinates"`
}

func collection(n int) *Collection { return &Collection{"FeatureCollection", []Feature{}, n} }
func (c *Collection) add(id string, shape Geometry, props map[string]any) {
	c.Features = append(c.Features, Feature{"Feature", id, shape, props})
}
func point(lat, lon float64) Geometry { return Geometry{"Point", []float64{lon, lat}} }

const earth = 6371000.0
const rad = math.Pi / 180

func distance(lat1, lon1, lat2, lon2 float64) float64 {
	y, x := math.Sin((lat1-lat2)*rad/2), math.Sin((lon1-lon2)*rad/2)
	return 2 * earth * math.Asin(math.Sqrt(min(1, y*y+math.Cos(lat1*rad)*math.Cos(lat2*rad)*x*x)))
}

// A counterclockwise, inscribed walk envelope. The exact spherical distance
// test below is independent of the display polygon's resolution.
func envelope(lat, lon, radius float64) (Geometry, error) {
	if radius <= 0 {
		return point(lat, lon), nil
	}
	if math.Abs(lat)*rad+radius/earth >= math.Pi/2 {
		return Geometry{}, invalid("walking envelope intersects a pole")
	}
	angle := radius / earth
	sy, cy := math.Sincos(lat * rad)
	sd, cd := math.Sincos(angle)
	ring := make([][]float64, 0, 49)
	for i := 0; i < 48; i++ {
		sn, cs := math.Sincos(-2 * math.Pi * float64(i) / 48)
		y := math.Asin(sy*cd + cy*sd*cs)
		x := lon + math.Atan2(sn*sd*cy, cd-sy*math.Sin(y))/rad
		if math.Abs(x) > 180 {
			return Geometry{}, invalid("walking envelope crosses the antimeridian")
		}
		ring = append(ring, []float64{x, y / rad})
	}
	ring = append(ring, ring[0])
	return Geometry{"Polygon", [][][]float64{ring}}, nil
}

func (w *Walk) defaults() {
	if w.Meters == 0 {
		w.Meters = 750
	}
	if w.Speed == 0 {
		w.Speed = 75
	}
}

const walkRule = "Walking uses great-circle distances, a constant speed and one capped final walk. Barriers and actual pedestrian routes are unknown."

type StationRow struct {
	Station   string   `json:"station_id"`
	Name      string   `json:"name"`
	Lat       *float64 `json:"lat"`
	Lon       *float64 `json:"lon"`
	Arrival   string   `json:"arrival"`
	Seconds   int      `json:"elapsed_seconds"`
	Transfers int      `json:"transfers"`
	Reach     float64  `json:"remaining_walk_m"`
}

func isochrone(ctx context.Context, root string, q IsoQuery) (Result[IsoQuery, StationRow], error) {
	var out Result[IsoQuery, StationRow]
	q.Walk.defaults()
	if q.Limit == 0 {
		q.Limit = 20
	}
	if q.Geometry == "" {
		q.Geometry = "stations"
	}
	g, err := start(ctx, root, &q.Query)
	if err != nil {
		return out, err
	}
	out.Summary, out.Request, out.Rows = g.Summary, q, []StationRow{}
	out.Rules = append(out.Rules, walkRule, "Times describe station arrivals, including the origin at zero. Envelopes can overlap. Do not sum areas. A zero residual radius is a point. Unlocated stations remain in rows and are omitted from GeoJSON.")
	stops := slices.Sorted(maps.Keys(g.best))
	slices.SortStableFunc(stops, func(a, b string) int { return cmp.Compare(g.best[a].sec, g.best[b].sec) })
	out.Map = collection(g.Reachable - g.Unlocated)
	end := min(len(stops), q.Offset+q.Limit)
	if end < len(stops) {
		out.Next = &end
	}
	for _, id := range stops[min(q.Offset, end):end] {
		p := g.best[id]
		st := g.graph.Stops[id]
		row := StationRow{id, st.Name, st.Lat, st.Lon, g.instant(p.sec), p.sec, max(0, p.rides-1), min(float64(q.Meters), float64((q.Budget*60-p.sec)*q.Speed)/60)}
		out.Rows = append(out.Rows, row)
		if st.Lat == nil {
			continue
		}
		shape := point(*st.Lat, *st.Lon)
		if q.Geometry == "walk_catchments" {
			shape, err = envelope(*st.Lat, *st.Lon, row.Reach)
			if err != nil {
				return out, err
			}
		}
		out.Map.add(id, shape, map[string]any{"name": st.Name, "elapsed_seconds": p.sec, "arrival": row.Arrival, "remaining_walk_m": row.Reach})
	}
	return finish(out)
}

type AccessRow struct {
	Target
	Status      string   `json:"status"`
	Via         string   `json:"via_station_id,omitempty"`
	WalkMeters  *float64 `json:"walk_m,omitempty"`
	WalkSeconds *int     `json:"walk_seconds,omitempty"`
	Elapsed     *int     `json:"elapsed_seconds,omitempty"`
	Arrival     string   `json:"arrival,omitempty"`
}
type AccessSummary struct {
	Targets       int `json:"targets"`
	Reached       int `json:"reached"`
	Unknown       int `json:"unknown"`
	Weight        int `json:"total_weight"`
	ReachedWeight int `json:"reached_weight"`
	UnknownWeight int `json:"unknown_weight"`
}

func access(ctx context.Context, root string, q AccessQuery) (Result[AccessQuery, AccessRow], error) {
	var out Result[AccessQuery, AccessRow]
	q.Walk.defaults()
	seen := map[string]bool{}
	for i, t := range q.Targets {
		if seen[t.ID] || strings.TrimSpace(t.ID) == "" || strings.TrimSpace(t.ID) != t.ID {
			return out, invalid("provide distinct nonblank target IDs without padding")
		}
		seen[t.ID] = true
		if t.Weight == 0 {
			q.Targets[i].Weight = 1
		}
	}
	g, err := start(ctx, root, &q.Query)
	if err != nil {
		return out, err
	}
	out.Summary, out.Request, out.Map = g.Summary, q, collection(len(q.Targets))
	out.Rules = append(out.Rules, walkRule, "Targets counted once by supplied ID. Include walking from the origin. Use the fastest modeled option. Unknown means reachable station coordinates were missing. Published service gaps can also hide matches.")
	totals := &AccessSummary{Targets: len(q.Targets)}
	out.Access = totals
	ids := slices.Sorted(maps.Keys(g.best))
	for _, t := range q.Targets {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		totals.Weight += t.Weight
		row := AccessRow{Target: t, Status: "no_match_in_budget"}
		for _, id := range ids {
			st := g.graph.Stops[id]
			if st.Lat == nil {
				continue
			}
			d := distance(*st.Lat, *st.Lon, t.Lat, t.Lon)
			if d > float64(q.Meters) {
				continue
			}
			walk := int(math.Ceil(d * 60 / float64(q.Speed)))
			sec := g.best[id].sec + walk
			if sec > q.Budget*60 || row.Elapsed != nil && *row.Elapsed <= sec {
				continue
			}
			row.Status, row.Via = "reached", id
			row.Elapsed, row.WalkSeconds, row.WalkMeters = &sec, &walk, &d
			row.Arrival = g.instant(sec)
		}
		if row.Elapsed != nil {
			totals.Reached++
			totals.ReachedWeight += t.Weight
		} else if g.Unlocated > 0 {
			row.Status = "unknown"
			totals.Unknown++
			totals.UnknownWeight += t.Weight
		}
		out.Rows = append(out.Rows, row)
		out.Map.add(t.ID, point(t.Lat, t.Lon), map[string]any{"name": t.ID, "status": row.Status, "elapsed_seconds": row.Elapsed, "weight": t.Weight})
	}
	return finish(out)
}
