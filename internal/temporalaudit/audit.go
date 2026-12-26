// Package temporalaudit counts distinct roster members by timestamp evidence.
// It consumes local CSV streams and has no access to a store or the network.
package temporalaudit

import (
	"crypto/sha256"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type Config struct {
	Start      int64 `json:"start_unix"`
	End        int64 `json:"end_unix"`
	BinSeconds int64 `json:"bin_seconds"`
	MaxAge     int64 `json:"max_age_seconds"`
}

type Report struct {
	Schema        string `json:"schema"`
	Config        Config `json:"config"`
	RosterSHA256  string `json:"roster_sha256"`
	RowsSHA256    string `json:"rows_sha256"`
	RosterSize    int    `json:"roster_size"`
	RowsRead      int64  `json:"rows_read"`
	OutsideWindow int64  `json:"outside_window"`
	OutsideRoster int64  `json:"outside_roster"`
	Bins          []Bin  `json:"bins"`
}

type Bin struct {
	Start           int64   `json:"start_unix"`
	End             int64   `json:"end_unix"`
	Listed          int     `json:"listed"`
	NoRow           int     `json:"no_row"`
	StaleOnly       int     `json:"stale_only"`
	Uncertain       int     `json:"uncertain"`
	Reasons         Reasons `json:"uncertain_by_reason"`
	Recent          int     `json:"recent"`
	RecentInService int     `json:"recent_in_service"`
}

type Reasons struct {
	MissingOnly int `json:"missing_only"`
	InvalidOnly int `json:"invalid_only"`
	FutureOnly  int `json:"future_only"`
	Mixed       int `json:"mixed"`
}

const (
	// Upper exclusive limit for Unix seconds through year 9999.
	endLimit  = 253402300800
	maxBins   = 100_000
	maxRoster = 100_000
	maxCells  = 16_000_000
)

// OR one byte per (bin, ID). Repeating or reordering a row cannot change
// the result. Never combine a service flag and an age from different rows.
type evidence uint8

const (
	missing evidence = 1 << iota
	invalid
	future
	stale
	recent
	recentInService
)

func timestamp(s string) (int64, bool) {
	t, err := strconv.ParseUint(s, 10, 64)
	return int64(t), err == nil && t < endLimit
}

func classify(snapshot int64, device string, service bool, maxAge int64) evidence {
	t, ok := timestamp(device)
	switch {
	case device == "" || (ok && t == 0):
		return missing
	case !ok:
		return invalid
	case t > snapshot:
		return future
	case snapshot-t > maxAge:
		return stale
	case service:
		return recent | recentInService
	default:
		return recent
	}
}

func (b *Bin) add(e evidence) {
	if e == 0 {
		b.NoRow++
		return
	}
	b.Listed++
	switch {
	case e&recent != 0:
		b.Recent++
		if e&recentInService != 0 {
			b.RecentInService++
		}
	case e == stale:
		b.StaleOnly++
	default:
		b.Uncertain++
		switch e {
		case missing:
			b.Reasons.MissingOnly++
		case invalid:
			b.Reasons.InvalidOnly++
		case future:
			b.Reasons.FutureOnly++
		default:
			b.Reasons.Mixed++
		}
	}
}

func readCSV(src io.Reader, header []string, visit func([]string) error) (string, error) {
	h := sha256.New()
	r := csv.NewReader(io.TeeReader(src, h))
	r.ReuseRecord = true
	fields, err := r.Read()
	if err != nil {
		return "", fmt.Errorf("header: %w", err)
	}
	if !slices.Equal(fields, header) {
		return "", fmt.Errorf("expected header %s", strings.Join(header, ","))
	}
	for n := 2; ; n++ {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			return fmt.Sprintf("%x", h.Sum(nil)), nil
		}
		if err != nil {
			return "", fmt.Errorf("record %d: %w", n, err)
		}
		if row[0] == "" || len(row[0]) > 256 || !utf8.ValidString(row[0]) || strings.TrimSpace(row[0]) != row[0] {
			return "", fmt.Errorf("record %d: invalid id", n)
		}
		if err := visit(row); err != nil {
			return "", fmt.Errorf("record %d: %w", n, err)
		}
	}
}

// Audit assigns rows by snapshot time in [Start, End). The last bin may be
// shorter. Invalid snapshots fail the entire audit because they cannot be
// assigned safely. Missing or invalid device times remain listed evidence.
func Audit(c Config, roster, rows io.Reader) (Report, error) {
	if c.Start < 0 || c.End <= c.Start || c.End > endLimit || c.BinSeconds <= 0 || c.MaxAge < 0 {
		return Report{}, errors.New("require 0 <= start < end <= 253402300800, positive bin seconds and nonnegative max age")
	}
	count := 1 + (c.End-c.Start-1)/c.BinSeconds
	if count > maxBins {
		return Report{}, fmt.Errorf("exceeds %d bins", maxBins)
	}
	ids := make(map[string]int)
	rosterHash, err := readCSV(roster, []string{"id"}, func(row []string) error {
		if _, found := ids[row[0]]; found {
			return errors.New("duplicate roster id")
		}
		if len(ids) >= maxRoster || int64(len(ids)+1)*count > maxCells {
			return fmt.Errorf("exceeds %d IDs or %d ID-bin pairs", maxRoster, maxCells)
		}
		ids[row[0]] = len(ids)
		return nil
	})
	if err != nil {
		return Report{}, fmt.Errorf("roster: %w", err)
	}
	if len(ids) == 0 {
		return Report{}, errors.New("empty roster")
	}
	cells := make([]evidence, int(count)*len(ids))
	out := Report{Schema: "civic-temporal-audit/v1", Config: c, RosterSize: len(ids), RosterSHA256: rosterHash}
	header := []string{"id", "snapshot_unix", "device_unix", "in_service"}
	out.RowsSHA256, err = readCSV(rows, header, func(row []string) error {
		at, ok := timestamp(row[1])
		if !ok {
			return errors.New("invalid snapshot_unix")
		}
		service := row[3] == "true" || row[3] == "1"
		if !service && row[3] != "false" && row[3] != "0" && row[3] != "" {
			return errors.New("invalid in_service")
		}
		out.RowsRead++
		if at < c.Start || at >= c.End {
			out.OutsideWindow++
			return nil
		}
		i, ok := ids[row[0]]
		if !ok {
			out.OutsideRoster++
			return nil
		}
		bin := int((at - c.Start) / c.BinSeconds)
		cells[bin*len(ids)+i] |= classify(at, row[2], service, c.MaxAge)
		return nil
	})
	if err != nil {
		return Report{}, fmt.Errorf("rows: %w", err)
	}
	out.Bins = make([]Bin, count)
	for i := range out.Bins {
		b := &out.Bins[i]
		b.Start = c.Start + int64(i)*c.BinSeconds
		b.End = b.Start + min(c.BinSeconds, c.End-b.Start)
		for _, e := range cells[i*len(ids) : (i+1)*len(ids)] {
			b.add(e)
		}
	}
	return out, nil
}
