package main

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/research"
)

const privateHeader = "kind,opaque_id,source_id,utc,local,east_m,north_m,latitude,longitude"
const panelHeader = "area_id,hour_id,ordinal,weekday,local_hour,fold,noise_reporting,noise_fresh,noise_usable,noise_known_active,noise_eligible,noise_unknown_reason,noise_median_db,noise_flags,bicing_reporting,bicing_fresh,bicing_usable,bicing_known_active,bicing_eligible,bicing_unknown_reason,bicing_median_fraction_change,bicing_flags"

// Verify the bytes actually consumed, even if a file changed since Verify.
func scan(ctx context.Context, dir string, seq int, f research.File, head string, visit func(int, []string) error) error {
	path := filepath.Join(dir, fmt.Sprintf("%02d-%s.csv.gz", seq, f.Kind))
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	digest := sha256.New()
	z, err := gzip.NewReader(io.TeeReader(io.LimitReader(file, f.Bytes+1), digest))
	if err != nil {
		return err
	}
	defer z.Close()
	limit := &io.LimitedReader{R: z, N: 1 << 30}
	r := csv.NewReader(limit)
	r.ReuseRecord = true
	header, err := r.Read()
	if err != nil || strings.Join(header, ",") != head || len(header) != strings.Count(head, ",")+1 {
		return errors.New("unexpected research table header")
	}
	for i := 0; i < f.Rows; i++ {
		if i%4096 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		row, e := r.Read()
		if e != nil {
			return fmt.Errorf("row %d: %w", i, e)
		}
		if e = visit(i, row); e != nil {
			return fmt.Errorf("row %d: %w", i, e)
		}
	}
	if _, err = r.Read(); err != io.EOF || limit.N == 0 || hex.EncodeToString(digest.Sum(nil)) != f.SHA {
		return errors.New("research table digest, size or row count mismatch")
	}
	return nil
}

type hour struct {
	id         string
	byDistrict [districtCount]counts
}

type audit struct {
	regions []district
	grid    []cell
	start   time.Time
	hours   []hour
}

func (a *audit) readMonth(ctx context.Context, dir string, seq, n int, m research.MonthStats) error {
	start, _, err := snapshot.Month(m.Month, "Europe/Madrid")
	if err != nil {
		return err
	}
	if seq == 0 {
		a.start = start.UTC()
	}
	offset := len(a.hours)
	if !a.start.Add(time.Duration(offset) * time.Hour).Equal(start) {
		return errors.New("non-contiguous research months")
	}
	areas := 0
	positions := make(map[[2]int]bool, n)
	ids := make(map[string]bool, n)
	err = scan(ctx, dir, seq, m.Files[3], privateHeader, func(i int, row []string) error {
		switch row[0] {
		case "area":
			x, e1 := strconv.Atoi(row[5])
			y, e2 := strconv.Atoi(row[6])
			pos := [2]int{x, y}
			if i >= n || e1 != nil || e2 != nil || x < 409875 || x > 450125 || y < 4559875 || y > 4610125 || x%250 != 125 || y%250 != 125 || positions[pos] || ids[row[1]] || row[1] == "" {
				return errors.New("invalid or duplicate area")
			}
			positions[pos], ids[row[1]] = true, true
			if seq == 0 {
				c := cell{id: row[1], east: x, north: y}
				if err := assign(&c, a.regions); err != nil {
					return err
				}
				a.grid = append(a.grid, c)
			} else if c := a.grid[i]; c.id != row[1] || c.east != x || c.north != y {
				return errors.New("grid changed across months")
			}
			areas++
		case "hour":
			expected := a.start.Add(time.Duration(len(a.hours)) * time.Hour).Format(time.RFC3339)
			if row[3] != expected || row[1] == "" || len(a.hours) >= offset+m.Hours {
				return errors.New("unexpected elapsed hour")
			}
			a.hours = append(a.hours, hour{id: row[1]})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if areas != n || len(a.hours) != offset+m.Hours {
		return errors.New("private mapping incomplete")
	}
	for _, d := range a.regions {
		if d.cells == 0 {
			return fmt.Errorf("district %s has no grid cells", d.code)
		}
	}
	err = scan(ctx, dir, seq, m.Files[0], panelHeader, func(i int, row []string) error {
		ordinal := offset + i/n
		c, h := &a.grid[i%n], &a.hours[ordinal]
		if row[0] != c.id || row[1] != h.id || row[2] != strconv.Itoa(ordinal) {
			return errors.New("unexpected panel area or hour")
		}
		joint, err := h.byDistrict[c.owner].observe(row)
		if joint {
			c.jointHours++
		}
		return err
	})
	if err != nil {
		return err
	}
	var total counts
	for _, h := range a.hours[offset:] {
		for _, k := range h.byDistrict {
			total.add(k)
		}
	}
	if total.joint != m.BothUsableCellHours || total.reported != m.BothCellHours || total.empty != m.EmptyCellHours || total.cells != m.CellHours {
		return errors.New("district totals differ from monthly coverage")
	}
	return nil
}

func (a *audit) read(ctx context.Context, dir string, d research.Dataset) error {
	for i, m := range d.Months {
		if err := a.readMonth(ctx, dir, i, d.Cells, m); err != nil {
			return fmt.Errorf("%s: %w", m.Month, err)
		}
	}
	seen := map[string]bool{}
	for _, h := range a.hours {
		if seen[h.id] {
			return errors.New("duplicate hour id")
		}
		seen[h.id] = true
	}
	return nil
}
