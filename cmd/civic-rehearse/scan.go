package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/window"
)

var (
	rejected = errors.New("rehearsal rejected")
	opaque   = regexp.MustCompile("^[0-9a-f]{24}$")
)

const maxRows = 2_000_000

type receipt struct {
	Schema      string `json:"schema"`
	Areas       int    `json:"areas"`
	Hours       int    `json:"hours"`
	Rows        int    `json:"rows"`
	Empty       int    `json:"empty"`
	NoiseUsable int    `json:"noise_usable"`
	BikesUsable int    `json:"bikes_usable"`
	BothUsable  int    `json:"both_usable"`
	NoiseMasked int    `json:"noise_masked"`
	BikesMasked int    `json:"bikes_masked"`
	FirstArea   string `json:"first_area_id"`
	LastArea    string `json:"last_area_id"`
	FirstHour   string `json:"first_hour_id"`
	LastHour    string `json:"last_hour_id"`
	Digest      string `json:"measurements_sha256"`
}

type request func(ctx context.Context, tool string, args, dst any) error

func pageValid(total, start, n int, next *int) bool {
	if n != min(window.MaxLimit, total-start) {
		return false
	}
	if start+n == total {
		return next == nil
	}
	return next != nil && *next == start+n
}

func areas(ctx context.Context, call request) ([]window.Cell, int, error) {
	var cells []window.Cell
	var count, hours int
	seen := map[string]bool{}
	locations := map[[2]int]bool{}
	for {
		start := len(cells)
		var page window.Areas
		if ctx.Err() != nil || call(ctx, "list_areas", window.Page{Offset: start, Limit: window.MaxLimit}, &page) != nil {
			return nil, 0, rejected
		}
		if start == 0 {
			count, hours = page.Count, page.Hours
			if count < 1 || count > 4000 || hours < 1 || hours > 18000 || count*hours > maxRows {
				return nil, 0, rejected
			}
		}
		if count != page.Count || hours != page.Hours || !pageValid(count, start, len(page.Cells), page.Next) {
			return nil, 0, rejected
		}
		for _, c := range page.Cells {
			loc := [2]int{c.X, c.Y}
			if !opaque.MatchString(c.ID) || seen[c.ID] || locations[loc] || c.X < -100000 || c.X > 100000 || c.Y < -100000 || c.Y > 100000 {
				return nil, 0, rejected
			}
			seen[c.ID] = true
			locations[loc] = true
			cells = append(cells, c)
		}
		if page.Next == nil {
			return cells, hours, nil
		}
	}
}

// Check relative time without reconstructing the calendar. A slice may
// begin on either occurrence of the repeated Sunday hour.
func tickValid(clock []window.Tick, t window.Tick) bool {
	if !opaque.MatchString(t.ID) || t.Weekday < 1 || t.Weekday > 7 || t.Hour < 0 || t.Hour > 23 || t.Fold < 0 || t.Fold > 1 {
		return false
	}
	if t.Fold == 1 && (t.Hour != 2 || t.Weekday != 7) {
		return false
	}
	if len(clock) == 0 {
		return true
	}
	prev := clock[len(clock)-1]
	if prev.Hour == 23 {
		return t.Weekday == prev.Weekday%7+1 && t.Hour == 0
	}
	if t.Weekday != prev.Weekday {
		return false
	}
	if t.Fold == 1 {
		return prev.Hour == 2 && prev.Fold == 0
	}
	return t.Hour == prev.Hour+1 || prev.Hour == 1 && t.Hour == 3 && t.Weekday == 7
}

func validMeasure(m window.Measure) bool {
	if m.Usable > m.Fresh || m.Fresh > m.Reporting || m.Usable > m.Active || (m.Usable == 0) != (m.Value == nil) {
		return false
	}
	if m.Value != nil && (math.IsInf(*m.Value, 0) || math.IsNaN(*m.Value)) {
		return false
	}
	if _, err := window.ReasonCode(m.Reason); err != nil || (m.Eligible == nil) != (m.Reason != "") || m.Eligible != nil && *m.Eligible != m.Active || m.Flags == nil {
		return false
	}
	var seen uint32
	for _, f := range m.Flags {
		b, e := window.Bits(f)
		if e != nil || b == 0 || strings.Contains(f, "|") || seen&b != 0 {
			return false
		}
		seen |= b
	}
	return true
}

func (s *receipt) count(r window.Row) {
	s.Rows++
	if r.Noise.Reporting == 0 && r.Bikes.Reporting == 0 {
		s.Empty++
	}
	if r.Noise.Usable > 0 {
		s.NoiseUsable++
	}
	if r.Bikes.Usable > 0 {
		s.BikesUsable++
	}
	if r.Noise.Usable > 0 && r.Bikes.Usable > 0 {
		s.BothUsable++
	}
	if r.Noise.Eligible == nil {
		s.NoiseMasked++
	}
	if r.Bikes.Eligible == nil {
		s.BikesMasked++
	}
}

// The digest binds typed geometry and every measurement in area-major order.
// Keep one clock, a compact geometry list and the current page in memory.
func scan(ctx context.Context, call request) (receipt, error) {
	cells, hours, e := areas(ctx, call)
	if e != nil {
		return receipt{}, rejected
	}
	s := receipt{Schema: "civic-rehearsal/v1", Areas: len(cells), Hours: hours, FirstArea: cells[0].ID, LastArea: cells[len(cells)-1].ID}
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	var clock []window.Tick
	seen := map[string]bool{}
	for _, cell := range cells {
		seen[cell.ID] = true
	}
	for j, cell := range cells {
		if encoder.Encode(cell) != nil {
			return receipt{}, rejected
		}
		for start := 0; start < hours; start += window.MaxLimit {
			var data window.Results
			args := window.Query{Area: cell.ID, Start: start, Limit: window.MaxLimit}
			if ctx.Err() != nil || call(ctx, "read_window", args, &data) != nil || data.Area != cell.ID || !pageValid(hours, start, len(data.Rows), data.Next) {
				return receipt{}, rejected
			}
			for k, r := range data.Rows {
				if r.Relative != start+k || !validMeasure(r.Noise) || !validMeasure(r.Bikes) {
					return receipt{}, rejected
				}
				if j == 0 {
					if seen[r.ID] || !tickValid(clock, r.Tick) {
						return receipt{}, rejected
					}
					seen[r.ID] = true
					clock = append(clock, r.Tick)
				} else if clock[r.Relative] != r.Tick {
					return receipt{}, rejected
				}
				if encoder.Encode(r) != nil {
					return receipt{}, rejected
				}
				s.count(r)
			}
		}
	}
	if ctx.Err() != nil || s.Rows != s.Hours*s.Areas {
		return receipt{}, rejected
	}
	s.FirstHour, s.LastHour = clock[0].ID, clock[hours-1].ID
	s.Digest = hex.EncodeToString(hash.Sum(nil))
	return s, nil
}
