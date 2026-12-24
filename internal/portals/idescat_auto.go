package portals

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"strings"
)

var preferredCode = regexp.MustCompile("^[0-9]{6}$")

// A preference may use a broader published division. A filter is binding.
type IdescatSelection struct {
	Table     string   `json:"table_id"`
	Division  string   `json:"division"`
	Available []string `json:"available_divisions"`
	Code      string   `json:"code,omitempty"`
	Broader   bool     `json:"broader"`
	Time      []string `json:"time_fields,omitempty"`
}

func autoIdescat(ctx context.Context, q Request, fetch Fetch) (Result, error) {
	if q.ResourceID != "" {
		return Result{}, fail("invalid_request", "query a table using dimension filters")
	}
	preferred := q.PreferredMunicipality
	division := ""
	for k, v := range q.Filters {
		if !idescatName.MatchString(k) || k == "LANG" || !idescatCode.MatchString(v) {
			return Result{}, fail("invalid_request", "invalid Idescat filter")
		}
		switch k {
		case "MUN", "COM", "PROV", "AT", "CAT", "AC", "DIS", "SEC":
			if division != "" || preferred != "" {
				return Result{}, fail("invalid_request", "use one strict territorial filter or a municipality preference")
			}
			division = strings.ToLower(k)
		}
	}
	catalog, err := idescat(ctx, "describe", Request{Portal: q.Portal, DatasetID: q.DatasetID, Limit: 100}, fetch)
	if err != nil {
		return Result{}, err
	}
	if catalog.More {
		return Result{}, fail("budget_exceeded", "too many territorial divisions")
	}
	byLevel := map[string]string{}
	selection := &IdescatSelection{Table: q.DatasetID}
	for _, child := range catalog.Datasets {
		level := strings.TrimPrefix(child.ID, q.DatasetID+"/")
		byLevel[level] = child.ID
		selection.Available = append(selection.Available, level)
	}
	if division == "" {
		// Without a location request use the regional aggregate if published.
		order := []string{"cat", "prov", "at", "com", "mun"}
		if preferred != "" {
			order = []string{"mun", "com", "at", "prov", "cat"}
		}
		for _, level := range order {
			if byLevel[level] != "" {
				division = level
				break
			}
		}
	}
	if byLevel[division] == "" {
		return Result{}, fail("invalid_request", "the requested territorial division is unavailable. Describe the table for valid divisions")
	}
	selection.Division = division
	selection.Broader = preferred != "" && division != "mun"
	if preferred != "" && division == "mun" {
		if !preferredCode.MatchString(preferred) || preferred == "000000" || preferred == "999999" {
			return Result{}, fail("invalid_request", "invalid municipality preference")
		}
		q.Filters = maps.Clone(q.Filters)
		if q.Filters == nil {
			q.Filters = map[string]string{}
		}
		q.Filters["MUN"] = preferred
	}
	q.DatasetID = byLevel[division]
	selection.Code = q.Filters[strings.ToUpper(division)]
	q.PreferredMunicipality = ""
	var data []byte
	out, err := idescat(ctx, "query", q, func(ctx context.Context, u string) ([]byte, error) {
		b, e := fetch(ctx, u)
		data = b
		return b, e
	})
	if err != nil {
		return Result{}, err
	}
	var d struct{ Role struct{ Geo, Time []string } }
	if json.Unmarshal(data, &d) != nil || len(d.Role.Geo) != 1 || d.Role.Geo[0] != strings.ToUpper(division) {
		return Result{}, fail("schema_changed", "unexpected Idescat geography")
	}
	for _, k := range append(d.Role.Geo, d.Role.Time...) {
		found := false
		for _, r := range out.Datasets[0].Resources {
			if r.ID == k {
				found = true
				break
			}
		}
		if !found {
			return Result{}, fail("schema_changed", "missing Idescat role dimension")
		}
	}
	selection.Time = d.Role.Time
	out.IdescatSelection = selection
	return out, nil
}

// ReplayIdescatCube verifies the original page and all HTTP inputs first.
// The server already returned the entire filtered cube, even for page one.
// Keep ordinary replay and the page hash unchanged.
func ReplayIdescatCube(ctx context.Context, store string, q Lookup) (Result, error) {
	return replay(ctx, store, q, true)
}
func expandIdescat(ctx context.Context, p Result, inputs []payload) (Result, error) {
	if p.Portal != "idescat" || p.Mode != "jsonstat_cells" || len(inputs) < 1 || p.Total == nil || *p.Total > 20000 || len(p.Datasets) != 1 {
		return Result{}, fail("invalid_request", "full_cube requires a verified Idescat cell capture")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	var d idescatDocument
	if json.Unmarshal(inputs[len(inputs)-1].Data, &d) != nil {
		return Result{}, fail("digest_mismatch", "invalid Idescat response")
	}
	q := p.Request
	q.DatasetID = p.Datasets[0].ID
	q.PreferredMunicipality = ""
	q.Offset = 0
	q.Limit = *p.Total
	if s := p.IdescatSelection; s != nil && s.Division == "mun" && s.Code != "" {
		q.Filters = maps.Clone(q.Filters)
		if q.Filters == nil {
			q.Filters = map[string]string{}
		}
		q.Filters["MUN"] = s.Code
	}
	cube, err := d.cube("query", q)
	if err != nil {
		return Result{}, err
	}
	if len(cube.Rows) != *p.Total || cube.More {
		return Result{}, fail("digest_mismatch", "inconsistent cube size")
	}
	// The same territorial code can refer to different classifications.
	// An aggregate or an ambiguous vintage must never match an area.
	if strings.HasSuffix(q.DatasetID, "/at") && d.Dimension["AT"] != nil {
		breaks := d.Dimension["AT"].Extension.Break
		if len(breaks) == 1 && idescatCode.MatchString(breaks[0].ID) {
			p.Datasets[0].Fields = append(p.Datasets[0].Fields, Field{Name: "AT_key", Type: "string", Label: "Territorial classification and non-aggregate area"})
			for _, r := range cube.Rows {
				if code, ok := r["AT"].(string); ok && code != "TOTAL" && idescatCode.MatchString(code) {
					r["AT_key"] = breaks[0].ID + "/" + code
				}
			}
		}
	}
	// Explicit four-part captures predate automatic selection. Recover
	// their geography and time from the verified JSON-stat input
	// only on full-cube reads. Ordinary page receipts stay byte-identical.
	if p.IdescatSelection == nil && len(d.Role.Geo) == 1 {
		split := strings.LastIndexByte(q.DatasetID, '/')
		level := q.DatasetID[split+1:]
		if split > 0 && strings.ToUpper(level) == d.Role.Geo[0] && d.Dimension[d.Role.Geo[0]] != nil {
			p.IdescatSelection = &IdescatSelection{Table: q.DatasetID[:split], Division: level, Available: []string{level}, Code: q.Filters[d.Role.Geo[0]], Time: d.Role.Time}
		}
	}
	p.Rows = cube.Rows
	p.Request = q
	p.More = false
	p.NextOffset = nil
	return p, nil
}
