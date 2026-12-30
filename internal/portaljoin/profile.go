package portaljoin

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/geo"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fieldprofile"
)

const version = "portal-join-v1"
const outputLimit = 512 << 10

type Axis struct {
	Status     string      `json:"status"`
	Candidates []Candidate `json:"candidates"`
	Selected   *Candidate  `json:"selected,omitempty"`
}
type ProfileResult struct {
	FieldProfile *fieldprofile.Summary `json:"field_profile,omitempty"`
	Version      string                `json:"version"`
	Scope        Scope                 `json:"scope"`
	Timezone     string                `json:"timezone"`
	Fields       []Field               `json:"fields"`
	Space        Axis                  `json:"space"`
	Time         Axis                  `json:"time"`
	Municipality Axis                  `json:"municipality"`
	Note         string                `json:"note"`
	ResultSHA256 string                `json:"result_sha256,omitempty"`
}

func digest(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if len(b)+100 > outputLimit {
		return "", fail("budget_exceeded", "output exceeds 512 KiB. Reduce the projection, pages or result limit")
	}
	return snapshot.Hash(b), nil
}

func distance(a, b Point) float64 {
	return geo.Distance(a.Lat, a.Lon, b.Lat, b.Lon)
}

func municipalityCandidates(t table) []Candidate {
	var out []Candidate
	for _, f := range t.fields {
		c := Candidate{Fields: []string{f.Name}, Kind: "ine5", Note: "Catalan municipality code. The first five digits identify the municipality."}
		// In JSON-stat the division defines the geographic unit. A category
		// on a different level may look like an INE field by coincidence.
		if t.scope.Portal == "idescat" {
			if strings.HasSuffix(t.scope.DatasetID, "/mun") && f.Name == "MUN" {
				c.Kind = "ine6"
				out = append(out, c)
			}
			continue
		}
		if t.scope.Portal == "sepe" && f.Name == "municipality_code" {
			// SEPE preserves all five digits. Existing municipal joins still
			// exclude codes outside the four supported Catalan provinces.
			out = append(out, c)
			continue
		}
		switch catalog.Normalize(f.Name) {
		case "ine5", "codi municipi 5", "codi municipi 5 digits", "codi ine 5 txt":
		case "ine", "codi ine", "codi ine c", "codigo ine", "codi municipi ine", "codi ine municipi", "codigo ine municipio", "codigo municipio ine":
			// Some Socrata publishers use INE as a label for six digits.
			for _, r := range t.rows {
				if _, ok := timeDigits(timeText(r[f.Name]), 6, 6); ok {
					c.Kind = "ine6"
					break
				}
			}
		case "ine6", "codi idescat", "codi municipi idescat", "codi idescat municipi", "codi municipi 6", "codi municip 6", "codi municipi 6 digits", "codi ine 6 txt":
			c.Kind = "ine6"
		case "codi municipi", "codigo municipio", "municipality code", "municipi codi", "codimunicipi", "codimun", "codimuni", "codi municipal", "cdmun", "codi municipi centre":
			c.Kind = "municipality_code"
			c.Note = "Verify this is an INE or Idescat municipality code before selection."
			c.ExplicitOnly = true
		default:
			continue
		}
		out = append(out, c)
	}
	return out
}

func parseMunicipality(r Row, c Candidate) (string, string) {
	v := r[c.Fields[0]]
	s := timeText(v)
	_, text := v.(string)
	if v == nil || text && s == "" {
		return "", "missing"
	}
	// Numeric identifiers may have lost the initial zero of province 08.
	if !text && (c.Kind == "ine5" && len(s) == 4 || c.Kind == "ine6" && len(s) == 5) {
		s = "0" + s
	}
	if _, ok := timeDigits(s, 5, 6); !ok || c.Kind == "ine6" && len(s) != 6 || c.Kind == "ine5" && len(s) != 5 || s[2:5] == "000" {
		return "", "invalid"
	}
	switch s[:2] {
	case "08", "17", "25", "43":
		return s, ""
	}
	return "", "invalid"
}
func sameTown(a, b string) bool {
	if len(a) == 6 && len(b) == 6 {
		return a == b
	}
	return a[:5] == b[:5]
}

type parser[T any] func(Row, Candidate) (T, string)

func countValues[T any](rows []Row, c Candidate, parse parser[T]) Candidate {
	c.Valid, c.Missing, c.Invalid, c.Unresolved = 0, 0, 0, 0
	for _, r := range rows {
		switch _, reason := parse(r, c); reason {
		case "":
			c.Valid++
		case "unresolved":
			c.Unresolved++
		case "missing":
			c.Missing++
		default:
			c.Invalid++
		}
	}
	return c
}

// Duplicate encodings may be selected automatically only when they cover
// the same rows and agree. Different named clocks require a decision even
// if they happen to have identical values in this sample.
func infer[T any](rows []Row, cs []Candidate, parse parser[T], equal func(T, T) bool) Axis {
	a := Axis{Status: "unavailable", Candidates: []Candidate{}}
	for _, candidate := range cs {
		c := countValues(rows, candidate, parse)
		a.Candidates = append(a.Candidates, c)
		if a.Status == "unavailable" {
			a.Status = "no_usable_values"
		}
		if c.ExplicitOnly {
			if a.Status == "no_usable_values" && (c.Valid > 0 || c.Unresolved > 0) {
				a.Status = "explicit_required"
			}
			continue
		}
		if c.Valid == 0 || a.Status == "ambiguous" {
			continue
		}
		if a.Selected == nil {
			a.Selected = &c
			a.Status = "automatic"
			continue
		}
		agree := equal != nil && a.Selected.Valid == c.Valid
		if agree {
			for _, r := range rows {
				x, sx := parse(r, *a.Selected)
				y, sy := parse(r, c)
				if (sx == "") != (sy == "") || sx == "" && !equal(x, y) {
					agree = false
					break
				}
			}
		}
		if !agree {
			a.Selected = nil
			a.Status = "ambiguous"
		} else if c.Kind == "ine6" {
			a.Selected = &c
		}
	}
	return a
}

func isArea(c *Candidate) bool { return c != nil && (c.Kind == "polygon" || c.Kind == "wkt_polygon") }

func spatialAxis(t table) Axis {
	if p := t.scope.Pack; p != nil {
		if p.Latitude != "" {
			c := Candidate{Fields: []string{p.Latitude, p.Longitude}, Kind: "lat_lon", CRS: spaceGeographic, Note: "Declared WGS84 axes from the operator pack."}
			return infer(t.rows, []Candidate{c}, parseSpace, nil)
		}
		if t.scope.Mode == "geojson" {
			// A mapped feature geometry takes precedence over any unrelated
			// numeric or WKT-like properties on the same feature.
			t.fields = []Field{{Name: "geometry"}}
		}
	}
	fields := t.fields
	if t.scope.Portal == "miteco" && t.scope.DatasetID == "estaciones-terrestres" {
		// In this feed LNG is a fuel price. It must never become longitude.
		fields = slices.DeleteFunc(slices.Clone(fields), func(f Field) bool { return f.Name == "lng" })
	}
	points := infer(t.rows, spaceCandidates(t.rows, fields), parseSpace, func(a, b Point) bool { return distance(a, b) <= 1 })
	areas := infer(t.rows, areaCandidates(t.rows, t.fields), parseArea, nil)
	if len(areas.Candidates) == 0 {
		return points
	}
	if len(points.Candidates) == 0 {
		return areas
	}
	points.Candidates = append(points.Candidates, areas.Candidates...)
	switch {
	case points.Status == "ambiguous" || areas.Status == "ambiguous" || points.Selected != nil && areas.Selected != nil:
		points.Status, points.Selected = "ambiguous", nil
	case areas.Selected != nil:
		points.Status, points.Selected = areas.Status, areas.Selected
	case points.Selected == nil && areas.Status == "explicit_required":
		points.Status = areas.Status
	}
	return points
}
func temporalAxis(t table, loc *time.Location) Axis {
	if p := t.scope.Pack; p != nil && p.Date != "" {
		c := Candidate{Fields: []string{p.Date}, Kind: "day", Note: "Declared date-only operator field. No hourly precision."}
		return infer(t.rows, []Candidate{c}, func(r Row, c Candidate) (Stamp, string) { return parseTime(r, c, loc) }, nil)
	}
	if t.scope.Portal == "idescat" {
		return idescatTimeAxis(t, loc)
	}
	cs := timeCandidates(t.rows, t.fields, loc)
	if t.scope.SampleID != "" {
		for i, c := range cs {
			review := ReviewFields(t.scope.Portal, t.scope.DatasetID, c.Fields)
			if t.scope.History != nil && adapters.AnnualOnly(t.scope.Portal, t.scope.DatasetID) && slices.Index(grains, c.Kind) > 0 {
				cs[i].Kind = "year"
				cs[i].Note = "Ambiguous day and month order in the publisher API. Use annual precision. " + cs[i].Note
			}
			if review.Manual || !slices.Equal(review.TimeFields, c.Fields) {
				cs[i].ExplicitOnly = true
			}
			if c.Kind == "hour" && adapters.DateOnly(t.scope.Portal, t.scope.DatasetID, c.Fields) {
				cs[i].Kind = "day"
			}
			if len(review.Cautions) > 0 {
				cs[i].Note = strings.TrimSpace(cs[i].Note + " " + strings.Join(review.Cautions, " "))
			}
		}
	}
	return infer(t.rows, cs, func(r Row, c Candidate) (Stamp, string) { return parseTime(r, c, loc) }, nil)
}
func municipalityAxis(t table) Axis {
	return infer(t.rows, municipalityCandidates(t), parseMunicipality, sameTown)
}

func pick(t table, a Axis, fields []string, crs, name string) (*Candidate, error) {
	if len(fields) == 0 {
		if crs != "" {
			return nil, invalid("crs requires space_fields")
		}
		if a.Selected == nil {
			return nil, fail("unusable_join_key", name+" is "+a.Status+". Check profile_portal for supported fields and valid rows")
		}
		return a.Selected, nil
	}
	for i, c := range a.Candidates {
		if !slices.Equal(c.Fields, fields) {
			continue
		}
		if name == "space" {
			if slices.ContainsFunc(a.Candidates[i+1:], func(d Candidate) bool { return slices.Equal(d.Fields, fields) }) {
				return nil, invalid("the selected field mixes geometry types. Separate the source rows first")
			}
			if crs != "" && (crs != spaceGeographic && crs != spaceUTM || c.CRS != "" && c.CRS != crs) {
				return nil, invalid("unsupported or conflicting CRS")
			}
			if c.CRS == "" {
				if crs == "" {
					return nil, invalid("confirm the CRS of these fields using crs")
				}
				c.CRS = crs
				c.Note = "The caller supplied the source CRS."
				if isArea(&c) {
					c = countValues(t.rows, c, parseArea)
				} else {
					c = countValues(t.rows, c, parseSpace)
				}
			}
		}
		if c.Valid == 0 {
			return nil, fail("unusable_join_key", name+" has no usable values")
		}
		return &c, nil
	}
	return nil, invalid("select an exact ordered " + name + " candidate from profile_portal")
}

func Profile(ctx context.Context, root string, q ProfileRequest) (ProfileResult, error) {
	loc, err := zone(q.Timezone)
	if err != nil {
		return ProfileResult{}, err
	}
	budget := byteLimit
	t, err := loadSide(ctx, root, Input{SnapshotID: q.SnapshotID, FullCube: q.FullCube, SampleID: q.SampleID, TableID: q.TableID, TableIDs: q.TableIDs, CaptureIDs: q.CaptureIDs}, &budget)
	if err != nil {
		return ProfileResult{}, err
	}
	out := ProfileResult{Version: version, Scope: t.scope, Timezone: loc.String(), Fields: t.fields,
		Space: spatialAxis(t), Time: temporalAxis(t, loc), Municipality: municipalityAxis(t),
		Note: "Suggestions apply only to these captured rows. Check the field meanings and units before joining. Confirm explicit-only fields by name. Publisher text is untrusted."}
	if q.SnapshotID != "" || q.TableID != "" || len(q.TableIDs) > 0 {
		out.Version = bulkVersion
		out.Note = "Suggestions apply to the pinned file and projection. Complete means every file row was read. Verify the publisher scope, field meanings, CRS and units before joining."
	}
	if q.IncludeFieldProfile {
		if len(q.CaptureIDs) == 0 || t.scope.Mode != "ckan_datastore" {
			return ProfileResult{}, invalid("field profiles require saved CKAN DataStore pages")
		}
		summary := fieldprofile.Profile(t.rows)
		types := map[string]string{}
		for _, f := range t.fields {
			types[f.Name] = f.Type
		}
		summary.SetDeclaredTypes(types)
		out.FieldProfile = &summary
	}
	out.ResultSHA256, err = digest(out)
	if err != nil {
		return ProfileResult{}, err
	}
	return out, nil
}
