package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress/snappy"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

type ExportReceipt struct {
	Tool          string   `json:"tool"`
	Format        string   `json:"format"`
	Rows          int      `json:"rows"`
	Pages         int      `json:"pages"`
	More          bool     `json:"more"`
	Fields        []string `json:"fields,omitempty"`
	SHA256        string   `json:"sha256"`
	RequestSHA256 string   `json:"request_sha256"`
	PageSHA256    []string `json:"page_sha256"`
	Next          any      `json:"next_request,omitempty"`
}

type record = map[string]any

func exportErr(s string) error { return &snapshot.Error{Code: "export_error", Message: s} }

// ExportResult is operator-only. It reuses the actual registered handlers,
// including their verification, paging, provider pins and profile restrictions.
func ExportResult(ctx context.Context, root string, tools []module.Tool, args []string, in io.Reader) (ExportReceipt, error) {
	var out ExportReceipt
	f := flag.NewFlagSet("export_result", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&out.Tool, "tool", "", "registered offline reader")
	f.StringVar(&out.Format, "format", "", "csv, parquet or geojson")
	path := f.String("out", "", "new local file")
	lat := f.String("lat-field", "", "WGS84 latitude field")
	lon := f.String("lon-field", "", "WGS84 longitude field")
	pages := f.Int("max-pages", 1, "page budget")
	if f.Parse(args) != nil || f.NArg() != 0 || *path == "" || *pages < 1 || *pages > 100 || !slices.Contains([]string{"csv", "parquet", "geojson"}, out.Format) {
		return out, exportErr("expected -tool NAME -format csv|geojson|parquet -out NEW_FILE [-max-pages 1..100]")
	}
	if (*lat == "" != (*lon == "")) || (*lat != "" && (*lat == *lon || out.Format != "geojson")) {
		return out, exportErr("provide distinct -lat-field and -lon-field for point GeoJSON only")
	}
	if _, err := os.Lstat(*path); !os.IsNotExist(err) {
		return out, exportErr("provide a new file path")
	}
	i := slices.IndexFunc(tools, func(t module.Tool) bool { return t.Name == out.Tool })
	if i < 0 || !slices.Contains([]string{
		"semantic_catalog", "audit_equivalence", "select_source", "source_history", "list_indicators", "match_indicators", "compare_territories", "find_factors", "list_directories", "discover_apis",
		"route_transit", "transit_isochrone", "analyze_accessibility",
		"read_table", "aggregate_table", "analyze_table", "pivot_table", "compare_groups", "analyze_series",
		"join_sources", "query_spatial", "get_geojson", "query_data", "get_weather_coverage", "get_coverage",
		"get_station_history", "read_mobility_flows", "read_mobility_gauges", "read_traffic", "read_idescat", "join_portals",
		"answer_query", "execute_plan", "preview_dataset", "search", "related_datasets", "recommend_sources", "search_datasets", "search_portal_catalog", "discover_sources",
	}, out.Tool) {
		return out, exportErr("unsupported or disabled offline reader")
	}
	b, err := io.ReadAll(io.LimitReader(in, module.MaxRequest+1))
	var req map[string]json.RawMessage
	if err != nil || len(b) > module.MaxRequest || !jsoncheck.UniqueJSON(b) || json.Unmarshal(b, &req) != nil || req == nil {
		return out, exportErr("expected a bounded JSON request")
	}
	out.RequestSHA256 = snapshot.Hash(b)
	var rows []record
	total := 0
	seen := map[string]bool{}
	for page := 0; page < *pages; page++ {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if _, ok := req["live_portals"]; ok {
			return out, exportErr("live portal access is not available during export")
		}
		result, err := tools[i].RunContext(ctx, root, b)
		if err != nil {
			return out, err
		}
		raw, err := json.Marshal(result)
		if err != nil {
			return out, err
		}
		total += len(raw)
		if total > 32<<20 {
			return out, exportErr("32 MiB page budget exceeded")
		}
		out.Pages++
		out.PageSHA256 = append(out.PageSHA256, snapshot.Hash(raw))
		var obj record
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if dec.Decode(&obj) != nil || obj == nil {
			return out, exportErr("invalid reader response")
		}
		field := out.Tool
		inner := field == "answer_query" || field == "execute_plan"
		if inner {
			field, _ = obj["tool"].(string)
			obj, _ = obj["result"].(record)
			if obj == nil {
				return out, exportErr("query is blocked")
			}
		}
		if out.Format == "geojson" && *lat == "" && (field == "transit_isochrone" || field == "analyze_accessibility") {
			collection, _ := obj["geojson"].(record)
			features, _ := collection["features"].([]any)
			sourceRows, _ := obj["rows"].([]any)
			if collection["type"] != "FeatureCollection" || len(features) != len(sourceRows) {
				return out, exportErr("some transit results lack geometry. Export a table to preserve every row")
			}
			obj["features"] = features
			field = "get_geojson"
		}
		if out.Format == "geojson" && *lat == "" && field != "get_geojson" {
			return out, exportErr("use get_geojson or specify WGS84 -lat-field and -lon-field")
		}
		pageRows, err := records(field, obj)
		if err != nil {
			return out, err
		}
		rows = append(rows, pageRows...)
		if len(rows) > 50000 {
			return out, exportErr("50000 row export limit exceeded")
		}
		out.More = false
		out.Next = nil
		for _, key := range []string{"offset", "cursor"} {
			value := obj["next_"+key]
			if value == nil || value == "" {
				continue
			}
			out.More = true
			if inner {
				break
			} // A continuation needs a direct call to the named reader.
			token, err := json.Marshal(value)
			if err != nil || seen[string(token)] || bytes.Equal(req[key], token) {
				return out, exportErr("reader returned a repeated continuation")
			}
			seen[string(token)] = true
			req[key] = token
			b, err = json.Marshal(req)
			if err != nil || len(b) > module.MaxRequest {
				return out, exportErr("continuation exceeds the request budget")
			}
			out.Next = req
			break
		}
		if !out.More || inner {
			break
		}
	}
	if len(rows) == 0 {
		return out, exportErr("no records to export")
	}
	out.Rows = len(rows)
	tmp, err := os.CreateTemp(filepath.Dir(*path), ".civic-result-*")
	if err != nil {
		return out, exportErr("cannot create temporary output")
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	w := io.MultiWriter(tmp, h)
	if out.Format == "geojson" {
		err = writeFeatures(w, rows, *lat, *lon)
	} else {
		out.Fields, err = writeTable(w, rows, out.Format)
	}
	if err != nil {
		return out, err
	}
	if err = tmp.Close(); err != nil {
		return out, err
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if os.Link(tmp.Name(), *path) != nil {
		return out, exportErr("cannot publish to a new file")
	}
	out.SHA256 = hex.EncodeToString(h.Sum(nil))
	return out, nil
}

func records(tool string, v record) ([]record, error) {
	if tool == "get_coverage" {
		return []record{v}, nil
	}
	name := map[string]string{
		"search": "matches", "related_datasets": "matches", "recommend_sources": "matches",
		"get_geojson": "features", "aggregate_table": "groups", "join_portals": "matches", "get_station_history": "runs", "get_weather_coverage": "stations", "read_traffic": "hours", "search_datasets": "matches", "discover_sources": "matches", "search_portal_catalog": "datasets",
	}[tool]
	if name == "" {
		name = "rows"
	}
	if groups, _ := v["groups"].([]any); tool == "query_data" && len(groups) > 0 {
		name = "groups"
	}
	values, _ := v[name].([]any)
	request, _ := v["request"].(record)
	if at, _ := request["at"].(string); tool == "get_station_history" && at != "" {
		return []record{v}, nil
	}
	var rows []record
	for _, item := range values {
		switch r := item.(type) {
		case record:
			if tool == "select_source" {
				// Eligibility is per candidate. Preserve the actual decision, including
				// abstentions, when the table leaves its JSON envelope.
				r = maps.Clone(r)
				r["selection_status"] = v["status"]
				r["selected_source_id"] = v["selected_source_id"]
				r["target_period"] = v["target_period"]
				r["selection_reasons"] = v["reasons"]
				r["selection_warnings"] = v["warnings"]
				r["result_sha256"] = v["result_sha256"]
			}
			rows = append(rows, r)
		case []any:
			names, _ := v["columns"].([]any)
			if len(names) != len(r) {
				return nil, exportErr("missing or inconsistent columns")
			}
			obj := record{}
			for i, x := range r {
				k, ok := names[i].(string)
				_, dup := obj[k]
				if !ok || dup || k == "" {
					return nil, exportErr("invalid column names")
				}
				obj[k] = x
			}
			rows = append(rows, obj)
		default:
			return nil, exportErr("expected row objects")
		}
	}
	return rows, nil
}

func coordinate(v any, bound float64) (float64, error) {
	switch v.(type) {
	case string, json.Number:
	default:
		return 0, exportErr("missing coordinate")
	}
	x, err := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(v)), 64)
	if err != nil || math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > bound {
		return 0, exportErr("invalid WGS84 coordinate")
	}
	return x, nil
}

func writeFeatures(w io.Writer, rows []record, lat, lon string) error {
	features := make([]record, 0, len(rows))
	for _, r := range rows {
		if lat == "" {
			if r["type"] != "Feature" || r["geometry"] == nil {
				return exportErr("use get_geojson or specify WGS84 -lat-field and -lon-field")
			}
			features = append(features, r)
			continue
		}
		y, err := coordinate(r[lat], 90)
		if err != nil {
			return err
		}
		x, err := coordinate(r[lon], 180)
		if err != nil {
			return err
		}
		features = append(features, record{"type": "Feature", "geometry": record{"type": "Point", "coordinates": []float64{x, y}}, "properties": r})
	}
	return json.NewEncoder(w).Encode(record{"type": "FeatureCollection", "features": features})
}

func textCell(x any) string {
	switch v := x.(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func writeTable(w io.Writer, rows []record, format string) ([]string, error) {
	keys := map[string]bool{}
	for _, r := range rows {
		for k := range r {
			if k == "" || strings.ContainsRune(k, 0) || len(k) > 256 {
				return nil, exportErr("invalid column name")
			}
			keys[k] = true
		}
	}
	if len(keys) == 0 || len(keys) > 256 || len(rows)*len(keys) > 1000000 {
		return nil, exportErr("too many export cells or invalid schema")
	}
	fields := slices.Sorted(maps.Keys(keys))
	if format == "csv" {
		writer := csv.NewWriter(w)
		if err := writer.Write(fields); err != nil {
			return nil, err
		}
		values := make([]string, len(fields))
		for _, r := range rows {
			for i, k := range fields {
				values[i] = textCell(r[k])
			}
			if err := writer.Write(values); err != nil {
				return nil, err
			}
		}
		writer.Flush()
		return fields, writer.Error()
	}
	return fields, writeColumnar(w, fields, rows)
}

// Preserve codes and exact decimal strings. Mixed JSON types use text.
// A missing cell has definition level 0, distinct from an empty string.
func writeColumnar(w io.Writer, fields []string, rows []record) error {
	group := parquet.Group{}
	kinds := map[string]string{}
	for _, k := range fields {
		kind := ""
		for _, r := range rows {
			next := "text"
			switch v := r[k].(type) {
			case nil:
				continue
			case bool:
				next = "bool"
			case json.Number:
				if _, err := v.Int64(); err == nil {
					next = "int"
				} else if strings.ContainsAny(string(v), ".eE") {
					next = "float"
				}
			}
			if kind == "" {
				kind = next
			} else if kind != next {
				if (kind == "int" || kind == "float") && (next == "int" || next == "float") {
					kind = "float"
				} else {
					kind = "text"
					break
				}
			}
		}
		if kind == "float" {
			for _, r := range rows {
				if n, ok := r[k].(json.Number); ok {
					f, err := n.Float64()
					if err != nil || math.IsInf(f, 0) || (!strings.ContainsAny(string(n), ".eE") && math.Abs(f) >= 1<<53) {
						kind = "text"
						break
					}
				}
			}
		}
		node := parquet.String()
		switch kind {
		case "bool":
			node = parquet.Leaf(parquet.BooleanType)
		case "int":
			node = parquet.Int(64)
		case "float":
			node = parquet.Leaf(parquet.DoubleType)
		}
		group[k] = parquet.Optional(node)
		kinds[k] = kind
	}
	schema := parquet.NewSchema("civic_result", group)
	writer := parquet.NewWriter(w, schema, parquet.Compression(&snappy.Codec{}))
	for _, r := range rows {
		record := make(parquet.Row, len(fields))
		for i, key := range fields {
			value := r[key]
			if value == nil {
				record[i] = parquet.NullValue().Level(0, 0, i)
				continue
			}
			var cell parquet.Value
			switch kinds[key] {
			case "bool":
				cell = parquet.BooleanValue(value.(bool))
			case "int":
				n, _ := value.(json.Number).Int64()
				cell = parquet.Int64Value(n)
			case "float":
				x, _ := value.(json.Number).Float64()
				cell = parquet.DoubleValue(x)
			default:
				cell = parquet.ByteArrayValue([]byte(textCell(value)))
			}
			record[i] = cell.Level(0, 1, i)
		}
		if _, err := writer.WriteRows([]parquet.Row{record}); err != nil {
			return err
		}
	}
	return writer.Close()
}
