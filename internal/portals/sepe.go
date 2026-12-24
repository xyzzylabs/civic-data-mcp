package portals

import (
	"bytes"
	"context"
	"encoding/csv"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// SEPE publishes one complete national file per calendar year. Only these
// three fixed URLs get the larger per-response allowance. All other portal
// reads keep their original budgets. Raw HTTP bytes stay in the capture.
const sepeBase = "https://sede.sepe.gob.es/es/portaltrabaja/resources/sede/datos_abiertos/datos/"
const sepeNote = "Spain, 2025. Filter month as YYYY-MM and municipality_code as five digits. Counts are text. Preserve suppressed values such as <5. Totals count matching rows."

var sepeTables = []struct{ id, title, file, measure string }{
	{"paro", "Paro registrado por municipio", "Paro", "total Paro Registrado"},
	{"contratos", "Contratos registrados por municipio", "Contratos", "Total Contratos"},
	{"demandantes", "Demandantes de empleo por municipio", "Dtes_empleo", "total Dtes Empleo"},
}

func sepeFile(stem string) string { return sepeBase + stem + "_por_municipios_2025_csv.csv" }
func responseLimit(raw string) int {
	for _, t := range sepeTables {
		if raw == sepeFile(t.file) {
			return 12 << 20
		}
	}
	return maxResponse
}

func sepeDatasets() []Dataset {
	var ds []Dataset
	for _, t := range sepeTables {
		ds = append(ds, Dataset{ID: t.id, Title: t.title + " · España 2025", URL: sepeFile(t.file), Publisher: "SEPE"})
	}
	return ds
}
func sepe(ctx context.Context, op string, q Request, fetch Fetch) (Result, error) {
	if q.ResourceID != "" {
		return Result{}, fail("invalid_request", "SEPE uses one fixed CSV per dataset")
	}
	out := Result{Mode: "curated_catalog", Note: sepeNote}
	for i, d := range sepeDatasets() {
		if op == "search" {
			if strings.Contains(catalog.Normalize(d.ID+" "+d.Title), catalog.Normalize(q.Query)) {
				out.Datasets = append(out.Datasets, d)
			}
			continue
		}
		if d.ID != q.DatasetID {
			continue
		}
		b, err := fetch(ctx, d.URL)
		if err != nil {
			return Result{}, err
		}
		return sepePage(ctx, op, q, d, sepeTables[i].measure, b)
	}
	if op != "search" {
		return Result{}, fail("invalid_request", "unknown SEPE dataset")
	}
	out.Total = count(len(out.Datasets))
	out.Datasets, out.More = slicePage(out.Datasets, q)
	return out, nil
}

var sepeMonth = regexp.MustCompile("^2025(0[1-9]|1[0-2])$")
var sepeMunicipality = regexp.MustCompile("^[0-9]{5}$")

func sepePage(ctx context.Context, op string, q Request, d Dataset, measure string, b []byte) (Result, error) {
	bad := fail("schema_changed", "unexpected SEPE 2025 municipal export")
	b = bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	if bytes.IndexByte(b, 0) >= 0 {
		return Result{}, bad
	}
	// The archived exports have Latin-1 text despite the HTTP charset.
	latin := !utf8.Valid(b)
	if latin {
		var decoded strings.Builder
		decoded.Grow(len(b))
		for _, c := range b {
			if c >= 128 && c < 160 {
				return Result{}, bad
			}
			decoded.WriteRune(rune(c))
		}
		b = []byte(decoded.String())
	}
	r := csv.NewReader(bytes.NewReader(b))
	r.Comma = ';'
	r.FieldsPerRecord = -1
	caption, err := r.Read()
	if err != nil || len(caption) < 5 || strings.TrimSpace(caption[4]) == "" {
		return Result{}, bad
	}
	header, err := r.Read()
	if err != nil || len(header) < 10 || len(header) > 24 {
		return Result{}, bad
	}
	r.FieldsPerRecord = len(header)
	names := []string{"month", "month_label", "ccaa", "region", "province_code", "province", "municipality_code", "municipality", "total"}
	labels := []string{"Código mes", "mes", "Código de CA", "Comunidad Autónoma", "Codigo Provincia", "Provincia", "Codigo Municipio", "Municipio", measure}
	for i, h := range header {
		label := strings.TrimSpace(h)
		name := label
		if i < len(names) {
			if label != labels[i] {
				return Result{}, bad
			}
			name = names[i]
		}
		d.Fields = append(d.Fields, Field{Name: name, Type: "text", Label: label})
	}
	if err := checkFields(d.Fields, q); err != nil {
		return Result{}, err
	}
	out := Result{Datasets: []Dataset{d}, Mode: "sepe_csv", Note: sepeNote}
	if latin {
		out.Note += " Decoded ISO-8859-1."
	}
	if op == "describe" {
		out.Total = count(len(d.Fields))
		out.Datasets[0].Fields, out.More = slicePage(d.Fields, q)
		return out, nil
	}
	// Check the whole file even when the requested page is already full.
	// Retain at most the selected rows, never a map for every municipality.
	matched := 0
	r.ReuseRecord = true
next:
	for n := 0; ; n++ {
		if n%1024 == 0 && ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		row, err := r.Read()
		if err == io.EOF {
			if n == 0 {
				return Result{}, bad
			}
			break
		}
		if err != nil || n >= 100000 || !sepeMonth.MatchString(row[0]) || !sepeMunicipality.MatchString(row[6]) {
			return Result{}, bad
		}
		row[0] = row[0][:4] + "-" + row[0][4:]
		for i, f := range d.Fields {
			if want, ok := q.Filters[f.Name]; ok && want != row[i] {
				continue next
			}
		}
		matched++
		if matched <= q.Offset || len(out.Rows) >= q.Limit {
			continue
		}
		item := map[string]any{}
		for i, f := range d.Fields {
			item[f.Name] = row[i]
		}
		if len(q.Columns) > 0 {
			selected := map[string]any{}
			for _, k := range q.Columns {
				selected[k] = item[k]
			}
			item = selected
		}
		out.Rows = append(out.Rows, item)
	}
	out.Total = count(matched)
	out.More = matched > q.Offset+len(out.Rows)
	return out, nil
}
