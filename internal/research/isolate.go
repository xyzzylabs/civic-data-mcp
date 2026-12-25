package research

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/window"
)

// Only the operator can translate a run's coordinates back to the source.
type AreaLink struct {
	Source string `json:"source_area_id"`
	East   int    `json:"east_m"`
	North  int    `json:"north_m"`
}
type HourLink struct {
	Source string `json:"source_hour_id"`
	UTC    string `json:"utc"`
}
type Mapping struct {
	Dataset string              `json:"dataset_sha256"`
	View    string              `json:"view_sha256"`
	Areas   map[string]AreaLink `json:"areas"`
	Hours   map[string]HourLink `json:"hours"`
}
type ViewReceipt struct {
	ID      string `json:"view_sha256"`
	Private string `json:"mapping_sha256"`
	Cells   int    `json:"areas"`
	Hours   int    `json:"hours"`
	Rows    int    `json:"rows"`
	Both    int    `json:"both_usable"`
}
type writer struct {
	idx       window.Index
	links     Mapping
	key       []byte
	dir       string
	sourceIDs []string
	buf       []byte
}

func (w *writer) flush() error {
	if len(w.buf) == 0 {
		return nil
	}
	var out bytes.Buffer
	z, _ := gzip.NewWriterLevel(&out, gzip.BestSpeed)
	if _, e := z.Write(w.buf); e != nil {
		return e
	}
	if e := z.Close(); e != nil {
		return e
	}
	dest := filepath.Join(w.dir, window.Filename(len(w.idx.Blocks)))
	if e := os.WriteFile(dest, out.Bytes(), 0400); e != nil {
		return e
	}
	w.idx.Blocks = append(w.idx.Blocks, window.Hash(out.Bytes()))
	w.buf = w.buf[:0]
	return nil
}

// Pack only finite numeric values and closed vocabularies. No strings from
// the panel or private map are copied into an agent-facing record.
func encodeMeasure(dst []byte, cols []string) error {
	var nums [5]uint16
	for j, raw := range cols[:5] {
		if j == 4 && cols[5] != "" {
			if raw != "" {
				return mismatch()
			}
			continue
		}
		v, e := strconv.ParseUint(raw, 10, 16)
		if e != nil {
			return mismatch()
		}
		nums[j] = uint16(v)
		binary.LittleEndian.PutUint16(dst[j*2:], nums[j])
	}
	code, e := window.ReasonCode(cols[5])
	if e != nil {
		return e
	}
	binary.LittleEndian.PutUint16(dst[10:], code)
	mask, e := window.Bits(cols[7])
	if e != nil {
		return e
	}
	binary.LittleEndian.PutUint32(dst[12:], mask)
	if (cols[6] == "") != (nums[2] == 0) {
		return mismatch()
	}
	if nums[2] > 0 {
		v, e := strconv.ParseFloat(cols[6], 64)
		if e != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return mismatch()
		}
		binary.LittleEndian.PutUint64(dst[16:], math.Float64bits(v))
	}
	return nil
}

func scanVerified(ctx context.Context, dir string, seq int, f File, fn func(int, []string) error) error {
	path, e := checked(dir, seq, f)
	if e != nil {
		return e
	}
	input, e := fileReader(path, maxTable)
	if e != nil {
		return e
	}
	defer input.Close()
	z, e := gzip.NewReader(input)
	if e != nil {
		return mismatch()
	}
	defer z.Close()
	r := csv.NewReader(io.LimitReader(z, 1<<30))
	r.FieldsPerRecord = 1 + strings.Count(headings[f.Kind], ",")
	head, e := r.Read()
	if e != nil || strings.Join(head, ",") != headings[f.Kind] {
		return mismatch()
	}
	r.ReuseRecord = true
	for n := 0; n < f.Rows; n++ {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		row, e := r.Read()
		if e != nil {
			return mismatch()
		}
		if e = fn(n, row); e != nil {
			return e
		}
	}
	if _, e = r.Read(); e != io.EOF {
		return mismatch()
	}
	_, e = checked(dir, seq, f)
	return e
}
func (w *writer) month(ctx context.Context, dir string, seq, base, cells, from, end int, m MonthStats) error {
	var hours []string
	start, _, e := snapshot.Month(m.Month, zone)
	if e != nil {
		return e
	}
	first := len(w.sourceIDs) == 0
	k := 0
	var origin AreaLink
	e = scanVerified(ctx, dir, seq, m.Files[3], func(_ int, row []string) error {
		switch row[0] {
		case "area":
			x, a := strconv.Atoi(row[5])
			y, b := strconv.Atoi(row[6])
			if a != nil || b != nil || k >= cells || x < 100000 || x > 900000 || y < 0 || y > 10000000 {
				return mismatch()
			}
			link := AreaLink{row[1], x, y}
			if k == 0 {
				origin = link
			}
			if first {
				token := opaque(w.key, "view/area", row[1])
				w.links.Areas[token] = link
				w.sourceIDs = append(w.sourceIDs, row[1])
				w.idx.Cells = append(w.idx.Cells, window.Cell{ID: token, X: x - origin.East, Y: y - origin.North})
			} else if link != w.links.Areas[w.idx.Cells[k].ID] {
				return mismatch()
			}
			k++
		case "hour":
			if len(hours) >= m.Hours || row[3] != start.Add(time.Duration(len(hours))*time.Hour).UTC().Format(time.RFC3339) {
				return mismatch()
			}
			hours = append(hours, row[1])
		}
		return nil
	})
	if e != nil {
		return e
	}
	if len(hours) != m.Hours || k != cells || len(w.links.Areas) != cells {
		return mismatch()
	}
	var clock [4]string
	return scanVerified(ctx, dir, seq, m.Files[0], func(n int, row []string) error {
		i, j := n/cells, n%cells
		ordinal := base + i
		if ordinal < from || ordinal >= end {
			return nil
		}
		if j == 0 {
			at := start.Add(time.Duration(i) * time.Hour)
			tick := window.Tick{ID: opaque(w.key, "view/hour", hours[i]), Weekday: (int(at.Weekday())+6)%7 + 1, Hour: at.Hour()}
			if at.Add(-time.Hour).Hour() == at.Hour() {
				tick.Fold = 1
			}
			clock = [4]string{number(ordinal), number(tick.Weekday), number(tick.Hour), number(tick.Fold)}
			w.links.Hours[tick.ID] = HourLink{hours[i], at.UTC().Format(time.RFC3339)}
			w.idx.Times = append(w.idx.Times, tick)
		}
		if row[0] != w.sourceIDs[j] || row[1] != hours[i] || [4]string(row[2:6]) != clock {
			return mismatch()
		}
		off := len(w.buf)
		w.buf = append(w.buf, make([]byte, window.Width)...)
		if e := encodeMeasure(w.buf[off:], row[6:14]); e != nil {
			return e
		}
		if e := encodeMeasure(w.buf[off+window.Width/2:], row[14:]); e != nil {
			return e
		}
		if j+1 == cells && len(w.idx.Times)%window.BlockHours == 0 {
			return w.flush()
		}
		return nil
	})
}

// Isolate exports a contiguous operator-selected interval. The whole source
// remains private. Pass a new independent key for each unrelated release.
func Isolate(ctx context.Context, store, id, keyPath, out string, from, count int) (ViewReceipt, error) {
	var receipt ViewReceipt
	key, e := readFile(keyPath, 32)
	if e != nil || len(key) != 32 || from < 0 || count < 1 || count > 18000 {
		return receipt, invalid("provide a fresh 32-byte run key, a start ordinal and an hour count")
	}
	d, e := Verify(ctx, store, id)
	if e != nil {
		return receipt, e
	}
	if from > d.Hours-count {
		return receipt, invalid("interval outside export")
	}
	if _, e = os.Lstat(out); !os.IsNotExist(e) {
		return receipt, invalid("choose an unused output path")
	}
	stage, e := os.MkdirTemp(filepath.Dir(out), ".isolating-")
	if e != nil {
		return receipt, e
	}
	defer os.RemoveAll(stage)
	w := writer{key: key, dir: filepath.Join(stage, "view"), links: Mapping{Dataset: id, Areas: map[string]AreaLink{}, Hours: map[string]HourLink{}}, idx: window.Index{Schema: window.Schema}}
	if e = os.Mkdir(w.dir, 0700); e != nil {
		return receipt, e
	}
	base := 0
	for seq, m := range d.Months {
		if base < from+count && base+m.Hours > from {
			if e = w.month(ctx, datasetPath(store, id), seq, base, d.Cells, from, from+count, m); e != nil {
				return receipt, e
			}
		}
		base += m.Hours
	}
	if e = w.flush(); e != nil {
		return receipt, e
	}
	if len(w.links.Hours) != count || len(w.idx.Times) != count {
		return receipt, mismatch()
	}
	b, e := json.Marshal(w.idx)
	if e != nil {
		return receipt, e
	}
	w.links.View = window.Hash(b)
	if e = os.WriteFile(filepath.Join(w.dir, "index.json"), b, 0400); e != nil {
		return receipt, e
	}
	r, e := window.Open(w.dir, w.links.View)
	if e != nil {
		return receipt, e
	}
	rows, both, e := r.Verify()
	if e != nil || rows != d.Cells*count {
		return receipt, mismatch()
	}
	b, e = json.Marshal(w.links)
	if e != nil {
		return receipt, e
	}
	if e = os.WriteFile(filepath.Join(stage, "mapping.json"), b, 0400); e != nil {
		return receipt, e
	}
	receipt = ViewReceipt{w.links.View, window.Hash(b), d.Cells, count, rows, both}
	b, e = json.Marshal(receipt)
	if e != nil {
		return ViewReceipt{}, e
	}
	if e = os.WriteFile(filepath.Join(stage, "receipt.json"), b, 0400); e != nil {
		return ViewReceipt{}, e
	}
	if e = os.Rename(stage, out); e != nil {
		return ViewReceipt{}, e
	}
	return receipt, nil
}
