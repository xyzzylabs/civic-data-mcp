// Command civic-districts verifies a private offline research export and
// aggregates its grid coverage. Run as the trusted operator, never in MCP.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/research"
)

const profileHeader = "period,district_code,district_name,cells,hours,cell_hours,noise_reporting_cell_hours,bicing_reporting_cell_hours,both_reporting_cell_hours,noise_usable_cell_hours,bicing_usable_cell_hours,both_usable_cell_hours,empty_cell_hours,both_usable_hours,noise_reporting_hours,bicing_reporting_hours,both_usable_pct,longest_joint_gap_hours,noise_fresh_cell_hours,bicing_fresh_cell_hours,noise_unknown_denominator_cell_hours,bicing_unknown_denominator_cell_hours"
const hourlyHeader = "hour_id,district_code,cells,noise_reporting_cells,bicing_reporting_cells,both_reporting_cells,noise_usable_cells,bicing_usable_cells,both_usable_cells,empty_cells"

type receipt struct {
	Schema   string            `json:"schema"`
	Dataset  string            `json:"dataset_sha256"`
	Boundary string            `json:"boundary_sha256"`
	Policy   string            `json:"attribution"`
	Cells    int               `json:"cells"`
	Hours    int               `json:"hours"`
	Split    int               `json:"multiple_district_candidates"`
	Touch    int               `json:"touch_only"`
	Never    int               `json:"never_jointly_usable_cells"`
	Files    map[string]string `json:"file_sha256"`
}

func saveCSV(path, header string, rows iter.Seq[[]string]) (string, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	w := csv.NewWriter(io.MultiWriter(f, h))
	err = w.Write(strings.Split(header, ","))
	if err == nil {
		for row := range rows {
			if err = w.Write(row); err != nil {
				break
			}
		}
	}
	w.Flush()
	if err == nil {
		err = w.Error()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (a *audit) save(dir string, d research.Dataset) (receipt, error) {
	rec := receipt{
		Schema: "civic-research-districts/v1", Dataset: d.ID, Boundary: d.BoundarySHA,
		Policy: "One district per 250 m square by largest EPSG:25831 overlap, including touches. Exact ties use the lowest code. Retain the original 500 m support.",
		Cells:  d.Cells, Hours: d.Hours, Files: map[string]string{},
	}
	var grid [][]string
	for _, c := range a.grid {
		rec.Split += bit(c.candidates > 1)
		rec.Touch += bit(c.overlap == 0)
		rec.Never += bit(c.jointHours == 0)
		grid = append(grid, []string{c.id, a.regions[c.owner].code, strconv.Itoa(c.candidates), strconv.FormatFloat(c.overlap, 'f', -1, 64), strconv.Itoa(c.jointHours)})
	}
	hourly := func(yield func([]string) bool) {
		for _, h := range a.hours {
			for i, r := range a.regions {
				if !yield(append([]string{h.id, r.code}, h.byDistrict[i].fields()...)) {
					return
				}
			}
		}
	}
	for _, tab := range []struct {
		name, header string
		rows         iter.Seq[[]string]
	}{
		{"grid.csv", "area_id,district_code,intersecting_districts,assigned_overlap_m2,both_usable_hours", slices.Values(grid)},
		{"profiles.csv", profileHeader, slices.Values(a.profiles(d))},
		{"hourly.csv", hourlyHeader, hourly},
		{"gaps.csv", "district_code,condition,from_utc,until_utc,hours", slices.Values(a.gaps())},
	} {
		sum, err := saveCSV(filepath.Join(dir, tab.name), tab.header, tab.rows)
		if err != nil {
			return rec, err
		}
		rec.Files[tab.name] = sum
	}
	return rec, nil
}

func fresh(path string) error {
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return errors.New("choose a new output directory")
	}
	return nil
}

func run(ctx context.Context, store, id, boundary, out string, stdout io.Writer) error {
	if store == "" || id == "" || boundary == "" || out == "" {
		return errors.New("provide -store, -dataset-sha256, -boundary and -out")
	}
	out = filepath.Clean(out)
	if err := fresh(out); err != nil {
		return err
	}
	d, err := research.Verify(ctx, store, id)
	if err != nil {
		return err
	}
	regions, err := readBoundary(boundary, d.BoundarySHA)
	if err != nil {
		return err
	}
	a := audit{regions: regions}
	if err = a.read(ctx, filepath.Join(store, "research", id), d); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(out), ".districts-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	rec, err := a.save(stage, d)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err = os.WriteFile(filepath.Join(stage, "receipt.json"), b, 0600); err != nil {
		return err
	}
	if err = fresh(out); err != nil {
		return err
	}
	if err = os.Rename(stage, out); err != nil {
		return err
	}
	_, err = stdout.Write(b)
	return err
}

func main() {
	store := flag.String("store", "", "verified research store")
	id := flag.String("dataset-sha256", "", "trusted coverage.json SHA-256")
	boundary := flag.String("boundary", "", "pinned Barcelona district JSON file")
	out := flag.String("out", "", "new private output directory")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(context.Background(), *store, *id, *boundary, *out, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
