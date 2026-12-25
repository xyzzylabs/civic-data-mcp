package layers

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func (r *run) keep(i int, row []string) bool {
	for _, f := range r.q.Where {
		if f.Layer == i && row[slices.Index(r.sources[i].columns, f.Column)] != f.Equals {
			return false
		}
	}
	return true
}
func (a *accumulator) table(i int, s source) error {
	spatial := false
	switch s.kind {
	case "traffic":
		spatial = a.has("road-map")
		a.Rule += " Match idTram to Tram by exact code. Count current states separately. Local road clock assumed."
	case "travel":
		a.Rule += " Local road clock assumed. No verified itinerary-to-section crosswalk. Count infoDisponible=1 separately."
	case "gauge-values":
		spatial = a.has("gauge-sites")
		if spatial && s.year != a.sources[a.refs["gauge-sites"]].year {
			return incompatible("gauge sites and values must share one edition year")
		}
		a.Rule += " Match trimmed gauge IDs within year. Count numeric IMD separately across day types."
	case "incidents":
		spatial = a.q.District != ""
		a.Rule += " Match numeric district codes only. No point locations."
	case "agenda", "culture", "auditoriums":
		spatial = true
	case "city-air":
		a.Rule += " Use date labels only. Count nonempty V slots. Regional matches use month, padded station EOI and pollutant."
	}
	if slices.Contains([]string{"agenda", "culture", "festivities", "festivals"}, s.kind) {
		a.Rule += " Listed date overlap with inclusive last day. Missing end covers start only. Exclude estimated, reversed or missing starts."
	}
	if a.area.Active() {
		switch {
		case spatial:
			a.Scope = "area"
		case a.q.Context:
			a.Scope = "time_only"
		default:
			return incompatible("no usable geometry for " + s.kind + " in this request. Supply the reference or explicitly allow include_context")
		}
	}
	if a.q.Grain == "snapshot" {
		a.Rule += " Spatial inventory ignores dates including unverified dates."
	}
	var monthStart, monthEnd time.Time
	if s.kind == "air-summary" {
		var err error
		monthStart, monthEnd, err = snapshot.Month(s.Source.DeclaredMonth, zone)
		if err != nil {
			return err
		}
	}
	return a.visit(s, func(row []string) error {
		if !a.keep(i, row) {
			a.Filtered++
			return nil
		}
		var start, end time.Time
		if a.q.Grain != "snapshot" {
			ok := true
			if s.kind == "air-summary" {
				start, end = monthStart, monthEnd
			} else {
				start, end, ok = Period(s.kind, row, a.loc)
			}
			if !ok {
				a.Undated++
				return nil
			}
			if !a.overlap(start, end) {
				a.OutOfTime++
				return nil
			}
		}
		state := inside
		matched := true
		switch s.kind {
		case "traffic":
			if spatial {
				state, matched = a.data.roads[strings.TrimSpace(row[0])]
			}
		case "gauge-values":
			if spatial {
				state, matched = a.data.gauges[strings.TrimSpace(row[1])]
			}
		case "incidents":
			if spatial {
				district, err := strconv.Atoi(strings.TrimSpace(row[2]))
				if err != nil || district < 1 || district > 10 {
					state = noPoint
				} else if fmt.Sprintf("%02d", district) != a.q.District {
					state = outside
				}
			}
		case "city-air":
			if a.has("air-summary") {
				province, p := strconv.Atoi(row[0])
				municipality, m := strconv.Atoi(row[2])
				station, t := strconv.Atoi(row[4])
				key := fmt.Sprintf("%02d%03d%03d/%s", province, municipality, station, row[5])
				matched = p == nil && m == nil && t == nil && a.data.air[key]
			}
		case "agenda":
			state = a.point(row[6], row[7])
		case "culture":
			state = a.point(row[3], row[4])
		case "auditoriums":
			state = a.point(row[14], row[15])
		}
		if !matched {
			a.NoKey++
		}
		if a.Scope == "area" {
			if !matched {
				return nil
			}
			if state == noPoint {
				a.Unlocated++
				return nil
			}
			if state == outside {
				a.Outside++
				return nil
			}
		}
		if a.q.Grain == "snapshot" {
			a.Summary.Records++
			return nil
		}
		a.record(start, end, func(c *Cell) {
			if s.kind == "city-air" && a.has("air-summary") && matched {
				c.add("regional_key_matches", 1)
			}
			if (s.kind == "traffic" || s.kind == "gauge-values") && spatial && matched {
				c.add("reference_matches", 1)
			}
			nativeMeasures(c, s.kind, row)
		})
		return nil
	})
}

func number(s string) (int64, bool) {
	// A 40-bit ceiling keeps any sum of at most 2.5 million rows in int64.
	n, e := strconv.ParseUint(strings.TrimSpace(s), 10, 40)
	return int64(n), e == nil
}
func nativeMeasures(c *Cell, k string, row []string) {
	sum := func(name, value string) {
		if n, ok := number(value); ok {
			c.add(name, n)
		} else {
			c.add(name+"_missing", 1)
		}
	}
	switch k {
	case "traffic":
		if len(row[2]) == 1 && row[2][0] >= '0' && row[2][0] <= '6' {
			c.add("state_"+row[2], 1)
		} else {
			c.add("other_states", 1)
		}
	case "travel":
		if row[1] == "1" {
			c.add("available", 1)
			if v, ok := number(row[3]); ok {
				c.observe("temps_actual", float64(v))
			}
		}
	case "city-air":
		var n int64
		for i := 9; i+1 < len(row); i += 2 {
			if strings.TrimSpace(row[i]) != "" && row[i+1] == "V" {
				n++
			}
		}
		c.add("nonempty_v_slots", n)
	case "air-summary":
		sum("reported_rows", row[6])
	case "incidents":
		sum("incidents", row[9])
	case "passengers":
		sum("passengers", row[13])
	case "vessels":
		sum("calls", row[7])
		sum("gross_tonnage", row[8])
	case "electricity":
		sum("published_value_sum", row[5])
	case "gauge-values":
		if n, ok := number(row[5]); ok {
			c.observe("valor_imd", float64(n))
			c.add("numeric_imd", 1)
		} else {
			c.add("missing_imd", 1)
		}
	}
}
