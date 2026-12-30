package portals

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// Tables v2 is a hierarchy of JSON-stat collections. Only a table with
// a territorial division is a cube of observations.
const idescatBase = "https://api.idescat.cat/taules/v2"

var (
	idescatPath = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}(/[0-9]{1,12}(/[0-9]{1,12}(/[a-z][a-z0-9_]{0,31})?)?)?$`)
	// Idescat publishes the comtec technology level as lowercase "nivtec".
	// Keep other lowercase parameters and generated row fields out of filters.
	idescatName = regexp.MustCompile(`^([A-Z][A-Z0-9_]{0,63}|nivtec)$`)
	idescatCode = regexp.MustCompile(`^[A-Za-z0-9_.:+-]{1,128}$`)
)

type idescatDimension struct {
	Label    string
	Category struct {
		Index json.RawMessage
		Label map[string]string
		Unit  map[string]map[string]any
	}
	Extension struct {
		Status map[string]string
		Break  []struct{ ID string } `json:"break"`
	}
	codes []string
}

type idescatDocument struct {
	Role                                         struct{ Geo, Time []string }
	Version, Class, Href, Label, Source, Updated string
	Link                                         struct {
		Item []struct{ Class, Href, Label string }
	}
	ID        []string
	Size      []int
	Dimension map[string]*idescatDimension
	Value     []*float64
	Status    json.RawMessage
	Extension struct {
		Status struct{ Label map[string]string }
	}
	Note []string
}

func idescat(ctx context.Context, op string, q Request, fetch Fetch) (Result, error) {
	endpoint := idescatBase
	if op != "search" {
		if !idescatPath.MatchString(q.DatasetID) {
			return Result{}, fail("invalid_request", "expected an Idescat path such as pmh/446/477/mun")
		}
		endpoint += "/" + q.DatasetID
	}
	if op == "query" && strings.Count(q.DatasetID, "/") == 2 && idescatPath.MatchString(q.DatasetID) {
		return autoIdescat(ctx, q, fetch)
	}
	leaf := strings.Count(q.DatasetID, "/") == 3
	if (op == "query" && !leaf) || (q.ResourceID != "" && (op != "describe" || !leaf || !idescatName.MatchString(q.ResourceID))) {
		return Result{}, fail("invalid_request", "select a full Idescat table and territory for queries. Only describe accepts a dimension as resource_id")
	}
	if op == "query" {
		endpoint += "/data"
		params := url.Values{}
		for name, code := range q.Filters {
			if !idescatName.MatchString(name) || name == "LANG" || !idescatCode.MatchString(code) {
				return Result{}, fail("invalid_request", "expected an Idescat dimension name and one category code per filter")
			}
			params.Set(name, code)
		}
		if len(params) > 0 {
			endpoint += "?" + params.Encode()
		}
	}
	b, err := fetch(ctx, endpoint)
	if err != nil {
		return Result{}, err
	}
	var d idescatDocument
	if !tabular.UniqueJSON(b) || json.Unmarshal(b, &d) != nil || d.Version != "2.0" || d.Label == "" || strings.SplitN(d.Href, "?", 2)[0] != strings.SplitN(endpoint, "?", 2)[0] {
		return Result{}, fail("schema_changed", "invalid Idescat JSON-stat document or resource identity")
	}
	if !leaf {
		return d.collection(q)
	}
	return d.cube(op, q)
}

func (d *idescatDocument) collection(q Request) (Result, error) {
	if d.Class != "collection" || d.Link.Item == nil {
		return Result{}, fail("schema_changed", "missing Idescat collection")
	}
	out := Result{Mode: "jsonstat_collection", Datasets: []Dataset{}, Note: "Use describe on the next dataset_id to browse statistic, node, table and territory. Only a territory supports query."}
	prefix := q.DatasetID
	if prefix != "" {
		prefix += "/"
	}
	matches := 0
	query := catalog.Normalize(q.Query)
	seen := map[string]bool{}
	for _, item := range d.Link.Item {
		id, ok := strings.CutPrefix(item.Href, idescatBase+"/")
		suffix, child := strings.CutPrefix(id, prefix)
		kind := "collection"
		if strings.Count(id, "/") == 3 {
			kind = "dataset"
		}
		if !ok || !child || strings.Contains(suffix, "/") || !idescatPath.MatchString(id) || item.Class != kind || item.Label == "" || seen[id] {
			return Result{}, fail("schema_changed", "invalid Idescat collection child")
		}
		seen[id] = true
		if query != "" && !strings.Contains(catalog.Normalize(id+" "+item.Label), query) {
			continue
		}
		if matches >= q.Offset && len(out.Datasets) < q.Limit {
			out.Datasets = append(out.Datasets, Dataset{ID: id, Title: item.Label, URL: item.Href, Publisher: "Idescat"})
		}
		matches++
	}
	out.Total = count(matches)
	out.More = matches > q.Offset+len(out.Datasets)
	return out, nil
}

// JSON-stat permits either a list of IDs or a map of IDs to positions.
// Reject gaps and duplicates before indexing a value by its coordinates.
func (dim *idescatDimension) index(size int) bool {
	if size < 1 || size > 100000 || dim == nil {
		return false
	}
	if json.Unmarshal(dim.Category.Index, &dim.codes) != nil {
		var positions map[string]int
		if json.Unmarshal(dim.Category.Index, &positions) != nil || len(positions) != size {
			return false
		}
		dim.codes = make([]string, size)
		for code, i := range positions {
			if i < 0 || i >= size || dim.codes[i] != "" {
				return false
			}
			dim.codes[i] = code
		}
	}
	if len(dim.codes) != size {
		return false
	}
	seen := map[string]bool{}
	for _, code := range dim.codes {
		if code == "" || seen[code] {
			return false
		}
		seen[code] = true
	}
	return true
}

func (d *idescatDocument) cube(op string, q Request) (Result, error) {
	if d.Class != "dataset" || len(d.ID) == 0 || len(d.ID) != len(d.Size) || len(d.Dimension) != len(d.ID) || len(d.ID) > 32 {
		return Result{}, fail("schema_changed", "invalid Idescat dimensions")
	}
	table := Dataset{ID: q.DatasetID, Title: d.Label, Publisher: "Idescat", URL: idescatBase + "/" + q.DatasetID, Updated: d.Updated}
	seen := map[string]bool{}
	cells := 1
	for i, name := range d.ID {
		dim := d.Dimension[name]
		if seen[name] || !idescatName.MatchString(name) || !dim.index(d.Size[i]) {
			return Result{}, fail("schema_changed", "invalid Idescat dimension index")
		}
		seen[name] = true
		if cells <= 20000 {
			cells *= d.Size[i]
		}
		table.Resources = append(table.Resources, Resource{ID: name, Name: fmt.Sprintf("%s (%d)", dim.Label, d.Size[i]), Mode: "jsonstat_categories"})
		table.Fields = append(table.Fields, Field{Name: name, Type: "category", Label: dim.Label}, Field{Name: name + "_label", Type: "string"})
		if len(dim.Extension.Status) > 0 {
			table.Fields = append(table.Fields, Field{Name: name + "_status", Type: "string"}, Field{Name: name + "_status_label", Type: "string"})
		}
		if len(dim.Category.Unit) > 0 {
			table.Fields = append(table.Fields, Field{Name: name + "_unit", Type: "object"})
		}
	}
	table.Fields = append(table.Fields, Field{Name: "value", Type: "number"}, Field{Name: "status", Type: "string"}, Field{Name: "status_label", Type: "string"})
	out := Result{Datasets: []Dataset{table}, Mode: "jsonstat_dimensions", Note: strings.TrimSpace(d.Source + " " + strings.Join(d.Note, " "))}
	if op == "describe" {
		if q.ResourceID == "" {
			out.Note = strings.TrimSpace(out.Note + " Describe with a dimension name as resource_id to list category codes. Query with one code per dimension to stay within the 20,000-cell limit.")
			return out, nil
		}
		dim := d.Dimension[q.ResourceID]
		if dim == nil {
			return Result{}, fail("invalid_request", "unknown Idescat dimension")
		}
		out.Mode = "jsonstat_categories"
		n := len(dim.codes)
		out.Total = count(n)
		out.More = q.Offset+q.Limit < n
		for i := q.Offset; i < min(n, q.Offset+q.Limit); i++ {
			code := dim.codes[i]
			row := map[string]any{"code": code, "label": dim.Category.Label[code]}
			if unit := dim.Category.Unit[code]; unit != nil {
				row["unit"] = unit
			}
			if status := dim.Extension.Status[code]; status != "" {
				row["status"] = status
				row["status_label"] = d.Extension.Status.Label[status]
			}
			out.Rows = append(out.Rows, row)
		}
		return out, nil
	}
	if cells > 20000 {
		return Result{}, fail("budget_exceeded", "use dimension filters to select at most 20,000 Idescat cells")
	}
	if len(d.Value) != cells {
		return Result{}, fail("schema_changed", "Idescat cell count does not match the dimensions")
	}
	for name, code := range q.Filters {
		dim := d.Dimension[name]
		if dim == nil || len(dim.codes) != 1 || dim.codes[0] != code {
			return Result{}, fail("invalid_request", "Idescat did not apply the requested filter. Check the dimension and category codes with describe_portal_dataset")
		}
	}
	if err := checkFields(table.Fields, q); err != nil {
		return Result{}, err
	}
	statuses, err := idescatStatuses(d.Status, cells)
	if err != nil {
		return Result{}, err
	}
	out.Mode = "jsonstat_cells"
	out.Total = count(cells)
	out.More = q.Offset+q.Limit < cells
	for i := q.Offset; i < min(cells, q.Offset+q.Limit); i++ {
		row := map[string]any{"value": nil}
		if v := d.Value[i]; v != nil {
			row["value"] = *v
		}
		if status := statuses[i]; status != "" {
			row["status"] = status
			row["status_label"] = d.Extension.Status.Label[status]
		}
		// JSON-stat cells are row-major. The last dimension varies fastest.
		idx := i
		for j := len(d.ID) - 1; j >= 0; j-- {
			name := d.ID[j]
			dim := d.Dimension[name]
			code := dim.codes[idx%d.Size[j]]
			idx /= d.Size[j]
			row[name] = code
			row[name+"_label"] = dim.Category.Label[code]
			if status := dim.Extension.Status[code]; status != "" {
				row[name+"_status"] = status
				row[name+"_status_label"] = d.Extension.Status.Label[status]
			}
			if unit := dim.Category.Unit[code]; unit != nil {
				row[name+"_unit"] = unit
			}
		}
		if len(q.Columns) > 0 {
			projected := map[string]any{}
			for _, col := range q.Columns {
				projected[col] = row[col]
			}
			row = projected
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

func idescatStatuses(raw json.RawMessage, n int) ([]string, error) {
	values := make([]string, n)
	if len(raw) == 0 {
		return values, nil
	}
	bad := fail("schema_changed", "invalid Idescat cell statuses")
	switch raw[0] {
	case '{':
		var sparse map[string]string
		if json.Unmarshal(raw, &sparse) != nil {
			return nil, bad
		}
		for key, v := range sparse {
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= n || strconv.Itoa(i) != key {
				return nil, bad
			}
			values[i] = v
		}
	case '[':
		if json.Unmarshal(raw, &values) != nil || len(values) != n {
			return nil, bad
		}
	case '"':
		var all string
		if json.Unmarshal(raw, &all) != nil {
			return nil, bad
		}
		for i := range values {
			values[i] = all
		}
	default:
		return nil, bad
	}
	return values, nil
}
