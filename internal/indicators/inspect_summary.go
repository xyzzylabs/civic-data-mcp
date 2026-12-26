package indicators

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type InspectGroup struct {
	Key      string           `json:"key"`
	Rows     int              `json:"rows"`
	Measures []InspectMeasure `json:"measures"`
}

type InspectMeasure struct {
	Field   string `json:"field"`
	Unit    string `json:"unit,omitempty"`
	Numeric int    `json:"numeric"`
	Missing int    `json:"missing"`
	Invalid int    `json:"invalid"`
	Flagged int    `json:"flagged"`
	// Only the statistical cube adapter supplies typed, public aggregates.
	// No numeric range is exposed from individual file or API records.
	Minimum *float64 `json:"minimum,omitempty"`
	Maximum *float64 `json:"maximum,omitempty"`
	basis   string
	Concept string `json:"concept,omitempty"`
	mixed   bool
}

var (
	inspectCode = regexp.MustCompile("^[A-Za-z0-9_.:+-]{1,128}$")
	inspectDate = regexp.MustCompile("^[0-9][0-9./:+TZ -]{1,39}$")
	inspectTown = regexp.MustCompile("^[0-9]{5,6}$")
)

func geometryKind(row map[string]any) string {
	g := row["geometry"]
	if g == nil {
		return "missing"
	}
	obj, _ := g.(map[string]any)
	name, _ := obj["type"].(string)
	switch name {
	case "Point", "MultiPoint", "LineString", "MultiLineString", "Polygon", "MultiPolygon", "GeometryCollection":
		return name
	}
	return "unknown"
}

func (o *Inspection) describe(page portals.Result) {
	// Expose category codes from verified statistical dimensions. Arbitrary
	// text such as names, addresses, identifiers and labels cannot be groups.
	missingFlag := len(page.Request.Columns) > 0 && slices.ContainsFunc(page.Datasets[0].Fields, func(f portals.Field) bool {
		return qualityField(f.Name) && !slices.Contains(page.Request.Columns, f.Name)
	})
	if missingFlag {
		o.Note += " No numeric counts are reported because this projection omits a quality field."
	}
	if page.Mode == "jsonstat_cells" {
		for _, field := range page.Datasets[0].Fields {
			if field.Type == "category" && !slices.Contains([]string{"auto", "time", "geometry", "municipality"}, field.Name) && (len(page.Request.Columns) == 0 || slices.Contains(page.Request.Columns, field.Name)) {
				o.GroupOptions = append(o.GroupOptions, field.Name)
			}
		}
	}
	for _, a := range []struct {
		name string
		axis portaljoin.Axis
	}{
		{"time", o.Profile.Time}, {"municipality", o.Profile.Municipality},
	} {
		if c := a.axis.Selected; c != nil && len(c.Fields) == 1 && c.Valid == len(page.Rows) {
			o.GroupOptions = append(o.GroupOptions, a.name)
		}
	}
	for _, col := range o.Profile.Columns {
		if col.Name == "geometry" && (page.Mode == "arcgis_geojson" || page.Mode == "geojson") {
			o.GroupOptions = append(o.GroupOptions, "geometry")
			o.Geometry = map[string]int{}
			for _, row := range page.Rows {
				o.Geometry[geometryKind(row)]++
			}
		}
		if page.Mode == "jsonstat_cells" {
			if col.Name == "value" && len(page.Request.Columns) == 0 {
				o.Measures = append(o.Measures, InspectMeasure{Field: "value"})
			}
			continue
		}
		if missingFlag {
			continue
		}
		m := fieldSemantic(col.Name, col.DeclaredType)
		unit, ok := lookupUnit(m.Unit)
		if m.Role == "measurement" && ok && unit.use != describeOnly {
			o.Measures = append(o.Measures, InspectMeasure{Field: col.Name, Unit: m.Unit})
		}
	}
	// Some dates and category codes carry free text. Reject the entire grouping
	// option if even one value falls outside the narrowly allowed formats.
	o.GroupOptions = slices.DeleteFunc(o.GroupOptions, func(key string) bool {
		for _, row := range page.Rows {
			if o.key(key, row) == "" {
				return true
			}
		}
		return false
	})
	slices.Sort(o.GroupOptions)
}

func (o *Inspection) key(key string, row map[string]any) string {
	valid := inspectCode
	switch key {
	case "geometry":
		return geometryKind(row)
	case "time":
		key = o.Profile.Time.Selected.Fields[0]
		valid = inspectDate
	case "municipality":
		key = o.Profile.Municipality.Selected.Fields[0]
		valid = inspectTown
	}
	v, ok := valueText(row[key])
	if !ok || !valid.MatchString(v) {
		return ""
	}
	return v
}

// Count labels only on fields admitted by describe. Prefer concept codes
// before time when a statistical slice contains more than one measure.
func (o *Inspection) chooseGroup(page portals.Result) string {
	order := []string{"CONCEPT", "time", "municipality", "geometry"}
	for _, key := range o.GroupOptions {
		if !slices.Contains(order[:4], key) {
			order = append(order, key)
		}
	}
	for i, key := range order {
		if i < 4 && !slices.Contains(o.GroupOptions, key) {
			continue
		}
		distinct := map[string]bool{}
		for _, row := range page.Rows {
			label := o.key(key, row)
			if label == "" {
				distinct = nil
				break
			}
			distinct[label] = true
			if len(distinct) > 100 {
				break
			}
		}
		if len(distinct) >= 2 && len(distinct) <= 100 {
			return key
		}
	}
	return ""
}

func (o *Inspection) summarize(ctx context.Context, page portals.Result) error {
	var flags []string
	for _, c := range o.Profile.Columns {
		if qualityField(c.Name) || page.Mode == "jsonstat_cells" && strings.HasSuffix(c.Name, "_status") {
			flags = append(flags, c.Name)
		}
	}
	template := slices.Clone(o.Measures)
	byKey := map[string]int{}
	group := o.Request.GroupBy
	if group == "auto" {
		group = o.ResolvedGroup
	}
	for _, row := range page.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		var g *InspectGroup
		if group != "" {
			key := o.key(group, row)
			i, ok := byKey[key]
			if !ok {
				if len(byKey) >= 100 {
					return fail("budget_exceeded", "more than 100 groups, reduce the slice limit")
				}
				i = len(o.Groups)
				byKey[key] = i
				o.Groups = append(o.Groups, InspectGroup{Key: key, Measures: slices.Clone(template)})
			}
			g = &o.Groups[i]
			g.Rows++
		}
		flagged := slices.ContainsFunc(flags, func(field string) bool {
			raw := row[field]
			if raw == nil {
				return false
			}
			s, ok := raw.(string)
			return !ok || strings.TrimSpace(s) != ""
		})
		for i := range o.Measures {
			o.Measures[i].add(row, flagged, page.Mode == "jsonstat_cells")
			if g != nil {
				g.Measures[i].add(row, flagged, page.Mode == "jsonstat_cells")
			}
		}
	}
	slices.SortFunc(o.Groups, func(a, b InspectGroup) int { return cmp.Compare(a.Key, b.Key) })
	return nil
}

func (m *InspectMeasure) add(row map[string]any, flagged, cube bool) {
	if flagged {
		m.Flagged++
		return
	}
	value := row[m.Field]
	if s, ok := value.(string); value == nil || ok && strings.TrimSpace(s) == "" {
		m.Missing++
		return
	}
	if !cube {
		// Do not guess decimal or thousands separators in unreviewed text.
		if n, ok := value.(float64); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
			m.Numeric++
			return
		}
		raw, ok := valueText(value)
		if _, text := value.(string); text && strings.ContainsAny(raw, ".,") {
			ok = false
		}
		if ok {
			if n, err := sourceDecimal(&mapping{}, raw); err == nil && n != nil {
				m.Numeric++
				return
			}
		}
		m.Invalid++
		return
	}
	n, ok := value.(float64)
	if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
		m.Invalid++
		return
	}
	m.Numeric++
	concept, _ := row["CONCEPT"].(string)
	unit, ok := row["CONCEPT_unit"].(map[string]any)
	if !inspectCode.MatchString(concept) || !ok || len(unit) == 0 {
		m.mixed = true
	}
	raw, _ := json.Marshal(unit)
	basis := concept + "\x00" + string(raw)
	if m.basis != "" && m.basis != basis {
		m.mixed = true
	}
	if m.mixed {
		m.Concept = ""
		m.Minimum = nil
		m.Maximum = nil
		return
	}
	m.basis = basis
	m.Concept = concept
	if m.Minimum == nil || n < *m.Minimum {
		m.Minimum = &n
	}
	if m.Maximum == nil || n > *m.Maximum {
		m.Maximum = &n
	}
}
