package layers

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/regionpins"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// The reviewed profiles have a narrower contract than generic pack tables.
// Guard the positional readers against future changes to field order.
func municipalCapability(m snapshot.Manifest) (string, string) {
	kind := regionpins.Kind(m)
	if kind == "xema" && m.Transform == weather.Version && m.Parser == "xema-city-json/v1" {
		return kind, "hour"
	}
	if kind == "" || m.Transform != tabular.Version || m.Parser != "native-pack-table/v1" {
		return "", ""
	}
	columns := strings.Join(m.Profile.Columns, ",")
	switch kind {
	case "air":
		if columns == "codi_ine,municipi,codi_eoi,nom_estacio,data,magnitud,contaminant,unitats,latitud,longitud,h01,h02,h03,h04,h05,h06,h07,h08,h09,h10,h11,h12,h13,h14,h15,h16,h17,h18,h19,h20,h21,h22,h23,h24" {
			return kind, "day"
		}
	case "schools":
		if columns == "curs,codi_centre,denominaci_completa,nom_naturalesa,codi_municipi,nom_municipi,coordenades_geo_x,coordenades_geo_y" {
			return kind, ""
		}
	case "xema-stations":
		if columns == "codi_estacio,nom_estacio,latitud,longitud,codi_municipi,nom_municipi,nom_estat_ema" {
			return kind, ""
		}
	}
	return "", ""
}

// SchoolEdition is a directory selection convention for a local calendar
// window. September through August does not assert actual term dates.
func SchoolEdition(t time.Time) string {
	y := t.Year()
	if t.Month() < time.September {
		y--
	}
	return strconv.Itoa(y)
}

// RegionalPoint bounds the search centre, not registry membership. Zero longitude
// is also the omitted-field sentinel for request and evidence serialization.
func RegionalPoint(lat, lon float64) bool {
	return lat >= 40 && lat <= 43.5 && lon > 0 && lon <= 4
}

func (r *run) validateMunicipal() error {
	q := r.q
	spatial := r.area.Active() || q.PairRadius > 0
	if (q.Context && !r.has("power")) || q.District != "" || q.Clock != "" {
		return invalid("municipal joins use a circle or pair radius without district or road_clock. Time-only context requires NASA POWER")
	}
	if q.PairRadius > 0 {
		points := 0
		for _, s := range r.sources {
			if pointKind(s.kind) {
				points++
			}
		}
		if points < 2 {
			return invalid("pair_radius_m needs two point layers from schools, air and xema-stations")
		}
	}
	if q.Grain == "hour" && r.has("air") {
		return incompatible("XVPCA dates support day or coarser joins. Slot clocks are unverified")
	}
	if r.has("xema") {
		if q.Grain == "snapshot" {
			return incompatible("use the XEMA directory for inventory, observations require time")
		}
		if !slices.Contains(weather.Stations(r.sources[r.refs["xema"]].Source), q.Station) {
			return invalid("select one weather_station code from the municipal XEMA capture")
		}
		if spatial && !r.has("xema-stations") {
			return incompatible("spatial XEMA needs the same city's xema-stations directory")
		}
	} else if q.Station != "" {
		return invalid("weather_station requires XEMA observations")
	}
	if q.Grain != "snapshot" {
		if !r.has("air") && !r.has("xema") && !r.has("power") {
			return incompatible("a temporal join requires observations")
		}
		if r.has("schools") {
			if !spatial {
				return invalid("supply a circle or pair_radius_m for school context")
			}
			edition := r.sources[r.refs["schools"]].year
			if SchoolEdition(r.edges[0]) != edition || SchoolEdition(r.edges[len(r.edges)-1].Add(-time.Nanosecond)) != edition {
				return incompatible("choose the school directory covering this window under the September to August selection convention")
			}
		}
	}
	return nil
}

func (r *run) municipalRules() {
	v := &r.out
	if r.q.Grain == "snapshot" {
		v.Rules = []string{"Inventory only. Layers follow snapshot_ids. No time alignment or inference of historical operation."}
	}
	if r.area.Active() || r.q.PairRadius > 0 {
		v.Rules = append(v.Rules, "WGS84 points. Inclusive local equirectangular distances in metres. Membership follows the source registry. The circle filters each layer independently.")
	}
	if r.q.PairRadius > 0 {
		v.Rules = append(v.Rules, "Spatial pairs compare distinct site IDs after filters. Layer indexes are zero-based. Up to 20 nearest examples per pair of layers. With XEMA, pair only its selected station. Pairs never multiply or filter layer totals.",
			"Only air and XEMA can have joint_buckets on pairs. Count the union of buckets with readings at both matched sites. Static context has no observation time.")
	}
	if r.has("xema") {
		if !r.has("power") {
			v.Rules = append(v.Rules, "joint_with_complete_weather counts joint buckets with at least one hour with both variables. A joint bucket otherwise accepts either variable.")
		}
		if r.has("air") && r.q.PairRadius > 0 {
			v.Rules = append(v.Rules, "paired_air_ids lists nearby EOI sites with readings in this bucket when the selected XEMA station has a usable hour. Absent when none match.")
		}
	}
	if r.has("air") && r.q.Grain != "snapshot" {
		v.Rules = append(v.Rules, "Align XVPCA calendar labels with local dates only. Joint buckets do not imply simultaneous readings, full-day coverage or exposure.")
	}
}

func (r *run) location(key, lat, lon string) (site, int) {
	x, e := strconv.ParseFloat(lat, 64)
	y, f := strconv.ParseFloat(lon, 64)
	p := site{key: key, lat: x, lon: y}
	if e != nil || f != nil || !RegionalPoint(x, y) {
		return site{key: key}, noPoint
	}
	if !r.area.Contains(x, y) {
		return p, outside
	}
	return p, inside
}

func (r *run) municipalDirectory(i int, s source, selectKey func(int, string) error) error {
	d := &r.data
	seen := map[string]bool{}
	err := r.visit(s, func(row []string) error {
		key, lat, lon := row[0], row[2], row[3]
		if s.kind == "schools" {
			key, lat, lon = row[1], row[7], row[6]
		}
		if seen[key] || strings.TrimSpace(key) == "" {
			return incompatible("ambiguous municipal reference key")
		}
		seen[key] = true
		if !r.keep(i, row) {
			d.schoolFiltered++
			return nil
		}
		p, state := r.location(key, lat, lon)
		if s.kind == "xema-stations" {
			d.stations[key] = state
		}
		switch state {
		case noPoint:
			d.unknown[i]++
		case outside:
			d.outside[i]++
		case inside:
			d.stats[i].Records++
			if s.kind == "schools" || r.q.Station == "" || key == r.q.Station {
				d.sites[i] = append(d.sites[i], p)
			}
			return selectKey(i, key)
		}
		return nil
	})
	if err == nil && s.kind == "xema-stations" && r.q.Station != "" && !seen[r.q.Station] {
		return incompatible("selected XEMA station missing from this directory")
	}
	return err
}

// Daily XVPCA records contain 24 native slots with no verified instant.
// Include empty cells in diagnostics but require a value to claim coverage.
func airValues(row []string) ([]float64, error) {
	if len(row) != 34 {
		return nil, fail("schema_changed", "expected 24 XVPCA slots")
	}
	values := make([]float64, 0, 24)
	for _, slot := range row[10:] {
		if slot == "" {
			continue
		}
		n, err := strconv.ParseFloat(slot, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, fail("schema_changed", "invalid XVPCA slot")
		}
		values = append(values, n)
	}
	return values, nil
}

func addAir(c *Cell, key string, values []float64) {
	c.add("numeric_slots", int64(len(values)))
	c.add("empty_slots", int64(24-len(values)))
	if len(values) == 0 {
		c.add("rows_without_values", 1)
		return
	}
	c.Records++
	for _, v := range values {
		c.observe(key, v)
	}
}

func (a *accumulator) municipalAir(i int, s source) error {
	inventory := a.q.Grain == "snapshot"
	if a.area.Active() {
		a.Scope = "area"
	}
	if inventory {
		a.Scope = "reference"
		a.Rule += " Count distinct EOI sites in this edition and ignore observation dates."
	} else {
		a.Rule += " Records are station-date-pollutant rows with at least one numeric slot. Ranges group by EOI, magnitude, pollutant and unit. No slot time or quality is inferred."
	}
	seen := map[[3]string]bool{}
	positions := map[string]site{}
	index := map[string]int{}
	return a.visit(s, func(row []string) error {
		if !a.keep(i, row) {
			a.Filtered++
			return nil
		}
		id := row[2]
		date := strings.TrimSuffix(row[4], "T00:00:00.000")
		key := [3]string{id, date, row[5]}
		if seen[key] {
			return incompatible("duplicate XVPCA station-date-pollutant key")
		}
		seen[key] = true
		p, state := a.location(id, row[8], row[9])
		prev, known := positions[id]
		if known && (prev.lat != p.lat || prev.lon != p.lon) {
			return incompatible("conflicting coordinates for one XVPCA site")
		}
		if inventory && known {
			return nil
		}
		positions[id] = p
		var day time.Time
		if !inventory {
			var err error
			day, err = time.ParseInLocation(time.DateOnly, date, a.loc)
			if err != nil {
				return fail("schema_changed", "invalid XVPCA date")
			}
			if !a.overlap(day, day.AddDate(0, 0, 1)) {
				a.OutOfTime++
				return nil
			}
		}
		if state == outside {
			a.Outside++
			return nil
		}
		if state == noPoint && (inventory || a.area.Active()) {
			a.Unlocated++
			return nil
		}
		sites := &a.data.sites[i]
		j, exists := index[id]
		if !exists && state == inside {
			j = len(*sites)
			index[id] = j
			if !inventory && a.q.PairRadius > 0 {
				p.present = make([]bool, len(a.cells))
			}
			*sites = append(*sites, p)
			if len(a.ReferenceKeys) < 32 {
				a.ReferenceKeys = append(a.ReferenceKeys, id)
			}
		}
		if inventory {
			a.Summary.Records++
			return nil
		}
		values, err := airValues(row)
		if err != nil {
			return err
		}
		series := fmt.Sprintf("%s/%s %s [%s]", id, row[5], row[6], row[7])
		// Every supported bucket contains the entire calendar date.
		b := sort.Search(len(a.cells), func(b int) bool { return a.edges[b+1].After(day) })
		addAir(&a.Summary, series, values)
		addAir(a.cells[b], series, values)
		if state == inside && len(values) > 0 && a.q.PairRadius > 0 {
			(*sites)[j].present[b] = true
		}
		return nil
	})
}
