package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/window"
)

type summary struct {
	Schema       string `json:"schema"`
	Areas        int    `json:"areas"`
	Hours        int    `json:"hours"`
	Rows         int    `json:"rows"`
	Empty        int    `json:"empty"`
	Noise        int    `json:"noise_usable"`
	Bikes        int    `json:"bikes_usable"`
	Both         int    `json:"both_usable"`
	NoiseMasked  int    `json:"noise_masked"`
	BikesMasked  int    `json:"bikes_masked"`
	FirstArea    string `json:"first_area_id"`
	LastArea     string `json:"last_area_id"`
	FirstHour    string `json:"first_hour_id"`
	LastHour     string `json:"last_hour_id"`
	Measurements string `json:"measurements_sha256"`
}

// The reader lists rows by area. The source lists them by elapsed hour.
// Transpose only row fingerprints, at most 64 MB for two million rows.
type observed struct {
	cells []window.Cell
	ticks []window.Tick
	rows  [][sha256.Size]byte
}

func fields(m window.Measure) [8]string {
	var out [8]string
	for i, n := range []uint16{m.Reporting, m.Fresh, m.Usable, m.Active} {
		out[i] = strconv.Itoa(int(n))
	}
	if m.Eligible != nil {
		out[4] = strconv.Itoa(int(*m.Eligible))
	}
	out[5] = m.Reason
	if m.Value != nil {
		out[6] = strconv.FormatFloat(*m.Value, 'f', -1, 64)
	}
	out[7] = strings.Join(m.Flags, "|")
	return out
}

// Compare canonical CSV values. A blank is distinct from a measured zero.
// Flag order is incidental to sensor traversal, so compare as a sorted list.
func fingerprint(noise, bikes [8]string) [sha256.Size]byte {
	pair := [2][8]string{noise, bikes}
	for i := range pair {
		flags := strings.Split(pair[i][7], "|")
		slices.Sort(flags)
		pair[i][7] = strings.Join(flags, "|")
	}
	b, _ := json.Marshal(pair)
	return sha256.Sum256(b)
}

var viewMismatch = errors.New("client summary differs from complete measurement view")

func inspect(ctx context.Context, r *window.Reader, want summary) (*observed, error) {
	first, e := r.List(window.Page{Limit: window.MaxLimit})
	if e != nil || first.Count != want.Areas || first.Hours != want.Hours {
		return nil, viewMismatch
	}
	r, e = r.Pinned()
	if e != nil {
		return nil, viewMismatch
	}
	dst := &observed{
		ticks: make([]window.Tick, first.Hours),
		rows:  make([][sha256.Size]byte, first.Count*first.Hours),
	}
	for offset := 0; offset < first.Count; offset += window.MaxLimit {
		page, e := r.List(window.Page{Offset: offset, Limit: window.MaxLimit})
		if e != nil || len(page.Cells) != min(first.Count-offset, window.MaxLimit) {
			return nil, viewMismatch
		}
		dst.cells = append(dst.cells, page.Cells...)
	}
	got := summary{Schema: "civic-rehearsal/v1", Areas: len(dst.cells), Hours: len(dst.ticks),
		FirstArea: dst.cells[0].ID, LastArea: dst.cells[len(dst.cells)-1].ID}
	h := sha256.New()
	enc := json.NewEncoder(h)
	for area, cell := range dst.cells {
		if enc.Encode(cell) != nil {
			return nil, viewMismatch
		}
		for start := 0; start < got.Hours; start += window.MaxLimit {
			if e := ctx.Err(); e != nil {
				return nil, e
			}
			page, e := r.Read(window.Query{Area: cell.ID, Start: start, Limit: window.MaxLimit})
			if e != nil || page.Area != cell.ID || len(page.Rows) != min(got.Hours-start, window.MaxLimit) {
				return nil, viewMismatch
			}
			for k, row := range page.Rows {
				i := start + k
				if area == 0 {
					dst.ticks[i] = row.Tick
				}
				if row.Relative != i || row.Tick != dst.ticks[i] || enc.Encode(row) != nil {
					return nil, viewMismatch
				}
				dst.rows[i*got.Areas+area] = fingerprint(fields(row.Noise), fields(row.Bikes))
				got.Rows++
				if row.Noise.Reporting == 0 && row.Bikes.Reporting == 0 {
					got.Empty++
				}
				if row.Noise.Value != nil {
					got.Noise++
				}
				if row.Bikes.Value != nil {
					got.Bikes++
				}
				if row.Noise.Value != nil && row.Bikes.Value != nil {
					got.Both++
				}
				if row.Noise.Eligible == nil {
					got.NoiseMasked++
				}
				if row.Bikes.Eligible == nil {
					got.BikesMasked++
				}
			}
		}
	}
	got.FirstHour = dst.ticks[0].ID
	got.LastHour = dst.ticks[got.Hours-1].ID
	got.Measurements = hex.EncodeToString(h.Sum(nil))
	if got != want {
		return nil, viewMismatch
	}
	return dst, nil
}
