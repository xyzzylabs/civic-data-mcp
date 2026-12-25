package layers

import (
	"math"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const (
	noPoint = iota
	inside
	outside
)

type references struct {
	sites                   [][]site
	schoolFiltered          int
	keys                    [][]string
	equipment               *equipment.Index
	positions               *bicing.Locations
	roads, gauges, stations map[string]int
	variables               map[string]string
	air                     map[string]bool
	stats                   []Cell
	outside, unknown        []int
}

func (r *run) point(lat, lon string) int {
	x, e := strconv.ParseFloat(strings.TrimSpace(lat), 64)
	y, f := strconv.ParseFloat(strings.TrimSpace(lon), 64)
	if e != nil || f != nil || math.IsNaN(x) || math.IsNaN(y) || x < 41 || x > 42 || y < 2 || y > 3 {
		return noPoint
	}
	if r.area.Contains(x, y) {
		return inside
	}
	return outside
}
func (r *run) visit(s source, fn func([]string) error) error {
	m, idx, raw, err := snapshot.LoadSource(r.root, s.ID)
	if err != nil {
		return err
	}
	_, err = tabular.Visit(m, idx, raw, fn)
	return err
}
func (r *run) references() error {
	n := len(r.sources)
	d := &r.data
	d.sites = make([][]site, n)
	d.stats = make([]Cell, n)
	d.keys = make([][]string, n)
	// Keep public reference IDs in source order for query_data lookups.
	// Do not sample names, descriptions, agenda attributes or other text.
	selectKey := func(i int, id string) error {
		if len(id) > 128 || strings.TrimSpace(id) == "" {
			return fail("schema_changed", "invalid reference identifier")
		}
		if len(d.keys[i]) < 32 {
			d.keys[i] = append(d.keys[i], id)
		}
		return nil
	}
	d.outside = make([]int, n)
	d.unknown = make([]int, n)
	d.roads = map[string]int{}
	d.gauges = map[string]int{}
	d.stations = map[string]int{}
	d.variables = map[string]string{}
	d.air = map[string]bool{}
	// Load the boundary first even when it follows the observation in the request.
	if j, ok := r.refs["districts"]; ok {
		seen := map[string]bool{}
		err := r.visit(r.sources[j], func(row []string) error {
			if seen[row[0]] {
				return incompatible("ambiguous district code")
			}
			seen[row[0]] = true
			hit := true
			var err error
			if r.q.District != "" {
				hit = row[0] == r.q.District
				if hit {
					err = r.area.SetDistrict(row[4])
				}
			} else if r.area.Active() {
				hit, err = r.area.Intersects(row[4])
			}
			if err != nil {
				return fail("schema_changed", "invalid district polygon")
			}
			if hit {
				d.stats[j].Records++
				return selectKey(j, row[0])
			} else {
				d.outside[j]++
			}
			return nil
		})
		if err != nil {
			return err
		}
		if r.q.District != "" && !seen[r.q.District] {
			return incompatible("selected district not in this edition")
		}
	}
	for i, s := range r.sources {
		switch s.kind {
		case "schools", "xema-stations":
			if err := r.municipalDirectory(i, s, selectKey); err != nil {
				return err
			}
		case "positions", "equipment":
			m, b, err := snapshot.LoadIndex(r.root, s.ID)
			if err != nil {
				return err
			}
			if s.kind == "positions" {
				d.positions, err = bicing.DecodeLocations(m, b)
				if err == nil {
					d.stats[i].Records = len(d.positions.Stations)
				}
			} else {
				d.equipment, err = equipment.Decode(m, b)
				if err == nil {
					d.stats[i].Records = len(d.equipment.Installations)
				}
			}
			if err != nil {
				return err
			}
		case "air-summary":
			if !r.has("city-air") {
				continue
			}
			for _, other := range r.sources {
				if other.kind == "city-air" && other.Source.DeclaredMonth != s.Source.DeclaredMonth {
					return incompatible("match air sources from the same month")
				}
			}
			err := r.visit(s, func(row []string) error {
				key := row[0] + "/" + row[4]
				if d.air[key] {
					return incompatible("ambiguous regional air key")
				}
				if r.keep(i, row) {
					d.air[key] = true
				}
				return nil
			})
			if err != nil {
				return err
			}
		case "road-map", "gauge-sites", "stations", "variables":
			err := r.visit(s, func(row []string) error {
				key := strings.TrimSpace(row[0])
				state := inside
				var index map[string]int
				switch s.kind {
				case "road-map":
					index = d.roads
					ok, e := r.area.Road(row[2])
					if e != nil {
						return fail("schema_changed", "invalid section polyline")
					}
					if !ok {
						state = outside
					}
				case "gauge-sites":
					index = d.gauges
					state = r.point(row[10], row[9])
				case "stations":
					index = d.stations
					state = r.point(row[2], row[3])
				case "variables":
					if _, ok := d.variables[key]; ok || key == "" {
						return incompatible("ambiguous variable code")
					}
					d.variables[key] = row[2]
				}
				if index != nil {
					if _, ok := index[key]; ok || key == "" {
						return incompatible("duplicate or empty reference key after trimming")
					}
					index[key] = state
				}
				switch state {
				case inside:
					d.stats[i].Records++
					return selectKey(i, row[0])
				case outside:
					d.outside[i]++
				case noPoint:
					d.unknown[i]++
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}
