package portals

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const socrataHost = "analisi.transparenciacatalunya.cat"
const sodaBase = "https://" + socrataHost

var sodaID = regexp.MustCompile("^[a-z0-9]{4}-[a-z0-9]{4}$")
var sodaName = regexp.MustCompile("^[a-z_][a-z0-9_]*$")

func socrata(ctx context.Context, op string, q Request, fetch Fetch) (Result, error) {
	if op == "search" {
		return sodaSearch(ctx, q, fetch)
	}
	if !sodaID.MatchString(q.DatasetID) || q.ResourceID != "" {
		return Result{}, fail("invalid_request", "expected a Generalitat Socrata ID such as tasf-thgu, without resource_id")
	}
	b, err := fetch(ctx, sodaBase+"/api/views/"+q.DatasetID+".json")
	if err != nil {
		return Result{}, err
	}
	var v struct {
		ID, Name, Attribution, AssetType string
		RowsUpdatedAt                    int64
		License                          struct{ Name string }
		Columns                          []struct{ FieldName, DataTypeName, Name string }
	}
	if json.Unmarshal(b, &v) != nil || v.AssetType != "dataset" || v.ID != q.DatasetID || v.Name == "" || len(v.Columns) == 0 {
		return Result{}, fail("schema_changed", "expected a Socrata dataset with named columns")
	}
	d := Dataset{ID: v.ID, Title: v.Name, URL: sodaBase + "/d/" + v.ID, Publisher: v.Attribution, License: v.License.Name}
	if v.RowsUpdatedAt > 0 {
		d.Updated = time.Unix(v.RowsUpdatedAt, 0).UTC().Format(time.RFC3339)
	}
	for _, col := range v.Columns {
		d.Fields = append(d.Fields, Field{Name: col.FieldName, Type: col.DataTypeName, Label: col.Name})
	}
	if err := checkFields(d.Fields, q); err != nil {
		return Result{}, err
	}
	out := Result{Mode: "socrata", Datasets: []Dataset{d}}
	if op == "describe" {
		out.Total = count(len(d.Fields))
		out.Datasets[0].Fields, out.More = slicePage(d.Fields, q)
		return out, nil
	}
	// SODA accepts exact matches as field=value query parameters. Neither
	// identifiers nor filter values are interpolated into a WHERE expression.
	p := url.Values{"$order": {":id"}, "$limit": {strconv.Itoa(q.Limit + 1)}, "$offset": {strconv.Itoa(q.Offset)}}
	for k, val := range q.Filters {
		if !sodaName.MatchString(k) {
			return Result{}, fail("invalid_request", "unsupported SODA filter name")
		}
		p.Set(k, val)
	}
	if q.GroupBy != "" {
		if err := checkFields(d.Fields, Request{Columns: []string{q.GroupBy}}); err != nil {
			return Result{}, err
		}
		p.Set("$select", q.GroupBy+",count(*) as civic_count")
		p.Set("$group", q.GroupBy)
		p.Set("$order", q.GroupBy)
		out.Mode = "socrata_counts"
	} else if len(q.Columns) > 0 {
		for _, k := range q.Columns {
			if !sodaName.MatchString(k) {
				return Result{}, fail("invalid_request", "unsupported SODA projection name")
			}
		}
		p.Set("$select", strings.Join(q.Columns, ","))
	}
	b, err = fetch(ctx, sodaBase+"/resource/"+v.ID+".json?"+p.Encode())
	if err != nil {
		return Result{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if !tabular.UniqueJSON(b) || dec.Decode(&out.Rows) != nil || out.Rows == nil || len(out.Rows) > q.Limit+1 {
		return Result{}, fail("schema_changed", "expected bounded Socrata rows")
	}
	allowed := map[string]bool{}
	if q.GroupBy != "" {
		allowed[q.GroupBy], allowed["civic_count"] = true, true
	} else if len(q.Columns) > 0 {
		for _, k := range q.Columns {
			allowed[k] = true
		}
	} else {
		for _, col := range d.Fields {
			allowed[col.Name] = true
		}
	}
	for _, r := range out.Rows {
		if r == nil {
			return Result{}, fail("schema_changed", "null Socrata row")
		}
		for k := range r {
			if !allowed[k] {
				return Result{}, fail("schema_changed", "unexpected column in Socrata data")
			}
		}
	}
	if len(out.Rows) > q.Limit {
		out.More = true
		out.Rows = out.Rows[:q.Limit]
	}
	out.Note = "SODA equality uses publisher types. Omitted values can be null. Rows are ordered by system ID within the live edition."
	if q.GroupBy != "" {
		out.Note = "Counts by publisher field, with null categories retained. Separate requests can reflect upstream changes."
		p.Del("$group")
		p.Del("$limit")
		p.Del("$offset")
		p.Del("$order")
		p.Set("$select", "count(*) as civic_count")
		raw, err := fetch(ctx, sodaBase+"/resource/"+v.ID+".json?"+p.Encode())
		if err != nil {
			return Result{}, err
		}
		var totals []struct {
			Count string `json:"civic_count"`
		}
		if !tabular.UniqueJSON(raw) || json.Unmarshal(raw, &totals) != nil || len(totals) != 1 {
			return Result{}, fail("schema_changed", "invalid SODA count response")
		}
		n, err := strconv.Atoi(totals[0].Count)
		if err != nil || n < 0 {
			return Result{}, fail("schema_changed", "invalid SODA count")
		}
		out.MatchedRecords = count(n)
		sum := 0
		seen := map[string]bool{}
		for _, row := range out.Rows {
			k, _ := json.Marshal(row[q.GroupBy])
			text, _ := row["civic_count"].(string)
			val, err := strconv.Atoi(text)
			if err != nil || val <= 0 || seen[string(k)] {
				return Result{}, fail("schema_changed", "invalid group count or repeated category")
			}
			if val > n-sum {
				return Result{}, fail("inconsistent_data", "group counts exceed the source count")
			}
			sum += val
			seen[string(k)] = true
		}
		if q.Offset == 0 && !out.More && sum != n {
			return Result{}, fail("inconsistent_data", "group counts do not match separate source count")
		}
	}
	return out, nil
}

func sodaSearch(ctx context.Context, q Request, fetch Fetch) (Result, error) {
	p := url.Values{"domains": {socrataHost}, "only": {"datasets"}, "limit": {strconv.Itoa(q.Limit)}, "offset": {strconv.Itoa(q.Offset)}, "order": {"dataset_id"}}
	if q.Query != "" {
		p.Set("q", q.Query)
	}
	b, err := fetch(ctx, sodaBase+"/api/catalog/v1?"+p.Encode())
	if err != nil {
		return Result{}, err
	}
	var v struct {
		ResultSetSize *int
		Results       []struct {
			Resource struct {
				ID, Type, Name, Attribution string
				Updated                     string `json:"data_updated_at"`
			}
			Metadata struct{ Domain, License string }
		}
	}
	if json.Unmarshal(b, &v) != nil || v.ResultSetSize == nil || v.Results == nil || len(v.Results) > q.Limit || *v.ResultSetSize < len(v.Results) {
		return Result{}, fail("schema_changed", "unexpected Socrata search page")
	}
	out := Result{Mode: "socrata_catalog", Total: v.ResultSetSize, More: q.Offset+len(v.Results) < *v.ResultSetSize}
	for _, item := range v.Results {
		r := item.Resource
		if !sodaID.MatchString(r.ID) || r.Type != "dataset" || item.Metadata.Domain != socrataHost || r.Name == "" {
			return Result{}, fail("schema_changed", "unexpected Socrata catalogue entry")
		}
		out.Datasets = append(out.Datasets, Dataset{ID: r.ID, Title: r.Name, URL: sodaBase + "/d/" + r.ID, Publisher: r.Attribution, License: item.Metadata.License, Updated: r.Updated})
	}
	return out, nil
}

func slicePage[T any](items []T, q Request) ([]T, bool) {
	end := min(len(items), q.Offset+q.Limit)
	return items[min(q.Offset, end):end], end < len(items)
}
