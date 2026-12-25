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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/research"
	"github.com/xyzzylabs/civic-data-mcp/internal/window"
)

const privateColumns = "kind,opaque_id,source_id,utc,local,east_m,north_m,latitude,longitude"
const panelColumns = "area_id,hour_id,ordinal,weekday,local_hour,fold,noise_reporting,noise_fresh,noise_usable,noise_known_active,noise_eligible,noise_unknown_reason,noise_median_db,noise_flags,bicing_reporting,bicing_fresh,bicing_usable,bicing_known_active,bicing_eligible,bicing_unknown_reason,bicing_median_fraction_change,bicing_flags"

var sourceMismatch = errors.New("source geometry, clock or measurements differ from released interval")

// Verify the exact compressed stream used in this pass in addition to the
// operator's initial full-store verification.
func scan(ctx context.Context, root string, seq int, file research.File, columns string, visit func(int, []string) bool) error {
	path := filepath.Join(root, fmt.Sprintf("%02d-%s.csv.gz", seq, file.Kind))
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() != file.Bytes {
		return sourceMismatch
	}
	f, e := os.Open(path)
	if e != nil {
		return sourceMismatch
	}
	defer f.Close()
	h := sha256.New()
	z, e := gzip.NewReader(io.TeeReader(io.LimitReader(f, file.Bytes+1), h))
	if e != nil {
		return sourceMismatch
	}
	defer z.Close()
	limit := &io.LimitedReader{R: z, N: 1 << 30}
	csvReader := csv.NewReader(limit)
	csvReader.ReuseRecord = true
	header, e := csvReader.Read()
	if e != nil || !slices.Equal(header, strings.Split(columns, ",")) {
		return sourceMismatch
	}
	for i := 0; i < file.Rows; i++ {
		if i%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		row, e := csvReader.Read()
		if e != nil || !visit(i, row) {
			return sourceMismatch
		}
	}
	if _, e = csvReader.Read(); e != io.EOF || limit.N == 0 || hex.EncodeToString(h.Sum(nil)) != file.SHA {
		return sourceMismatch
	}
	return nil
}

func utc(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func matchesClock(tick window.Tick, t time.Time) bool {
	// An earlier UTC instant with the same wall-clock reading is the first
	// occurrence of a repeated hour in Europe/Madrid.
	fold := 0
	if t.Add(-time.Hour).Format("2006-01-02T15") == t.Format("2006-01-02T15") {
		fold = 1
	}
	return tick.Fold == fold && tick.Hour == t.Hour() && tick.Weekday == 1+(int(t.Weekday())+6)%7
}

func (v *observed) compare(ctx context.Context, root string, d research.Dataset, links research.Mapping, from int) (string, string, error) {
	start, _, e := snapshot.Month(d.Months[0].Month, "Europe/Madrid")
	if e != nil {
		return "", "", sourceMismatch
	}
	areas := make([]research.AreaLink, len(v.cells))
	hours := make([]research.HourLink, len(v.ticks))
	ids := map[string]bool{}
	positions := map[[2]int]bool{}
	for i, c := range v.cells {
		a, ok := links.Areas[c.ID]
		pos := [2]int{a.East, a.North}
		if !ok || a.East < 100000 || a.East > 900000 || a.North < 0 || a.North > 10000000 || a.Source == "" || ids[a.Source] || ids[c.ID] || c.ID == a.Source || positions[pos] {
			return "", "", sourceMismatch
		}
		ids[a.Source], ids[c.ID], positions[pos] = true, true, true
		areas[i] = a
		if c.X != a.East-areas[0].East || c.Y != a.North-areas[0].North {
			return "", "", sourceMismatch
		}
	}
	for i, tick := range v.ticks {
		at := start.Add(time.Duration(i+from) * time.Hour)
		link, ok := links.Hours[tick.ID]
		if !ok || link.Source == "" || ids[tick.ID] || ids[link.Source] || tick.ID == link.Source || link.UTC != utc(at) || !matchesClock(tick, at) {
			return "", "", sourceMismatch
		}
		ids[link.Source], ids[tick.ID] = true, true
		hours[i] = link
	}
	checked, base := 0, 0
	for seq, m := range d.Months {
		if base < from+len(hours) && base+m.Hours > from {
			a, h := 0, 0
			e = scan(ctx, root, seq, m.Files[3], privateColumns, func(_ int, row []string) bool {
				switch row[0] {
				case "area":
					if a >= len(areas) {
						return false
					}
					src := areas[a]
					a++
					return row[1] == src.Source && row[5] == strconv.Itoa(src.East) && row[6] == strconv.Itoa(src.North)
				case "hour":
					i := base + h
					h++
					at := start.Add(time.Duration(i) * time.Hour)
					return row[3] == utc(at) && row[4] == at.Format(time.RFC3339) && (i < from || i >= from+len(hours) || row[1] == hours[i-from].Source)
				}
				return true
			})
			if e != nil || a != len(areas) || h != m.Hours {
				return "", "", sourceMismatch
			}
			e = scan(ctx, root, seq, m.Files[0], panelColumns, func(n int, row []string) bool {
				i := base + n/d.Cells - from
				if i < 0 || i >= len(hours) {
					return true
				}
				k := n % d.Cells
				t := v.ticks[i]
				if row[0] != areas[k].Source || row[1] != hours[i].Source || row[2] != strconv.Itoa(i+from) || row[3] != strconv.Itoa(t.Weekday) || row[4] != strconv.Itoa(t.Hour) || row[5] != strconv.Itoa(t.Fold) {
					return false
				}
				checked++
				return fingerprint([8]string(row[6:14]), [8]string(row[14:])) == v.rows[i*d.Cells+k]
			})
			if e != nil {
				return "", "", e
			}
		}
		base += m.Hours
	}
	if checked != len(v.rows) {
		return "", "", sourceMismatch
	}
	return hours[0].UTC, utc(start.Add(time.Duration(from+len(hours)) * time.Hour)), nil
}
