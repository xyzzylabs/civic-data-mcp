package research

import (
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type Request struct {
	ID string `json:"dataset_sha256" jsonschema:"Verified research export ID. Use the operator-issued SHA-256 of coverage.json."`
}

func datasetPath(root, id string) string { return filepath.Join(root, "research", id) }
func loadDataset(root, id string) (Dataset, error) {
	var d Dataset
	if !snapshot.DigestPattern.MatchString(id) {
		return d, invalid("expected dataset_sha256")
	}
	path := datasetPath(root, id)
	if checkDirectory(filepath.Dir(path)) != nil || checkDirectory(path) != nil {
		return d, problem("source_not_found", "research dataset unavailable")
	}
	b, e := readFile(filepath.Join(path, "coverage.json"), maxManifest)
	if e != nil {
		return d, e
	}
	if snapshot.Hash(b) != id || json.Unmarshal(b, &d) != nil || d.ID != "" || d.Schema != Schema || len(d.Months) < 1 || len(d.Months) > 24 || d.Cells < 1 || d.Cells > 4000 {
		return d, mismatch()
	}
	d.ID = id
	b, e = readFile(filepath.Join(path, "inputs.json"), maxManifest)
	if e != nil {
		return d, e
	}
	var idx IndexReceipt
	if snapshot.Hash(b) != d.IndexID || json.Unmarshal(b, &idx) != nil || idx.Plan.validate() != nil || idx.Plan.Boundary.SHA != d.BoundarySHA || len(idx.Plan.Months) != len(d.Months) || len(idx.Parts) != len(d.Months) {
		return d, mismatch()
	}
	hours := 0
	for i, m := range d.Months {
		if m.Month != idx.Plan.Months[i].Name || len(m.Files) != len(kinds) {
			return d, mismatch()
		}
		start, end, _ := snapshot.Month(m.Month, zone)
		if m.Hours != int(end.Sub(start).Hours()) || m.CellHours != d.Cells*m.Hours || m.Files[0].Rows != m.CellHours {
			return d, mismatch()
		}
		hours += m.Hours
		for j, f := range m.Files {
			if f.Kind != kinds[j] || !snapshot.DigestPattern.MatchString(f.SHA) || f.Bytes < 1 || f.Bytes > maxTable || f.Rows < 0 {
				return d, mismatch()
			}
		}
	}
	if hours != d.Hours || hours*d.Cells != d.CellHours {
		return d, mismatch()
	}
	return d, nil
}

func checked(path string, seq int, f File) (string, error) {
	file := filepath.Join(path, tableName(seq, f.Kind))
	hash, n, err := fileHash(file, maxTable)
	if err != nil {
		return "", err
	}
	if n != f.Bytes || hash != f.SHA {
		return "", mismatch()
	}
	return file, nil
}

// Verify also works on a clean store with just research/<dataset_sha256>.
// It checks all four files in every month, including the private mapping.
func Verify(ctx context.Context, root, id string) (Dataset, error) {
	d, e := loadDataset(root, id)
	if e != nil {
		return Dataset{}, e
	}
	for i, m := range d.Months {
		for _, f := range m.Files {
			if ctx.Err() != nil {
				return Dataset{}, ctx.Err()
			}
			if _, err := checked(datasetPath(root, id), i, f); err != nil {
				return Dataset{}, err
			}
		}
	}
	return d, nil
}
func Coverage(ctx context.Context, root string, q Request) (Dataset, error) {
	return Verify(ctx, root, q.ID)
}

type Query struct {
	Request
	Month  string `json:"month"`
	Table  string `json:"table" jsonschema:"panel for every area-hour, sensors for individual facts or links for site membership."`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}
type Result struct {
	ID      string     `json:"dataset_sha256"`
	Month   string     `json:"month"`
	File    File       `json:"file"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
	Offset  int        `json:"offset"`
	Next    *int       `json:"next_offset,omitempty"`
	Note    string     `json:"note"`
}

func Read(ctx context.Context, root string, q Query) (Result, error) {
	if q.Limit == 0 {
		q.Limit = 5
	}
	if q.Offset < 0 || q.Offset > 10000000 || q.Limit < 1 || q.Limit > 20 || q.Table != "panel" && q.Table != "sensors" && q.Table != "links" {
		return Result{}, invalid("expected a measurement table and limit 1..20")
	}
	d, err := loadDataset(root, q.ID)
	if err != nil {
		return Result{}, err
	}
	for i, m := range d.Months {
		if m.Month != q.Month {
			continue
		}
		for _, f := range m.Files {
			if f.Kind != q.Table {
				continue
			}
			if q.Offset > f.Rows {
				return Result{}, invalid("offset exceeds row count")
			}
			path, e := checked(datasetPath(root, q.ID), i, f)
			if e != nil {
				return Result{}, e
			}
			in, e := fileReader(path, maxTable)
			if e != nil {
				return Result{}, e
			}
			defer in.Close()
			z, e := gzip.NewReader(in)
			if e != nil {
				return Result{}, mismatch()
			}
			defer z.Close()
			r := csv.NewReader(io.LimitReader(z, 1<<30))
			r.FieldsPerRecord = 1 + strings.Count(headings[f.Kind], ",")
			cols, e := r.Read()
			if e != nil || strings.Join(cols, ",") != headings[q.Table] {
				return Result{}, mismatch()
			}
			result := Result{ID: q.ID, Month: q.Month, File: f, Columns: cols, Rows: [][]string{}, Offset: q.Offset, Note: "Empty values mean unknown. Read the masks and coverage rules. Opaque keys do not provide isolation."}
			end := min(f.Rows, q.Offset+q.Limit)
			for j := 0; j < end; j++ {
				if ctx.Err() != nil {
					return Result{}, ctx.Err()
				}
				row, e := r.Read()
				if e != nil {
					return Result{}, mismatch()
				}
				if j >= q.Offset {
					result.Rows = append(result.Rows, row)
				}
			}
			if end < f.Rows {
				result.Next = &end
			} else if _, e := r.Read(); e != io.EOF {
				return Result{}, mismatch()
			}
			if b, err := json.Marshal(result); err != nil || len(b) > 256<<10 {
				return Result{}, problem("budget_exceeded", fmt.Sprintf("reduce %s page size", q.Table))
			}
			return result, nil
		}
	}
	return Result{}, problem("outside_coverage", "month outside research dataset")
}
