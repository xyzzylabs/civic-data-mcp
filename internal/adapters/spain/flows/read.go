package flows

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type Request struct {
	SnapshotID  string `json:"snapshot_id" jsonschema:"Verified MITMS district flow snapshot from civic-flows."`
	Origin      string `json:"origin,omitempty" jsonschema:"Exact MITMS district ID, including any leading zero."`
	Destination string `json:"destination,omitempty" jsonschema:"Exact MITMS destination district ID."`
	Period      string `json:"periodo,omitempty" jsonschema:"Published departure hour 00 to 23, without timezone conversion."`
	Offset      int    `json:"offset,omitempty"`
	Limit       int    `json:"limit"`
}

type Cell struct {
	Period      string `json:"periodo"`
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	Status      string `json:"status" jsonschema:"partial, reported, absent_in_prefix, unreported or excluded_zone."`
	Rows        int    `json:"source_rows"`
	Trips       string `json:"expanded_trips,omitempty" jsonschema:"Decimal estimate summed only over the captured strata. Omitted if missing."`
	KM          string `json:"trip_km,omitempty" jsonschema:"Expanded great-circle trip-kilometres, decimal."`
}
type Selection struct {
	Cells      int `json:"cells"`
	WithRows   int `json:"cells_with_rows"`
	Excluded   int `json:"excluded_cells"`
	Absent     int `json:"absent_cells"`
	SourceRows int `json:"source_rows"`
}

// ReportedTotals includes only nonempty cells of a complete source file.
// It excludes unpublished values even if other pairs in the same hour exist.
type ReportedTotals struct {
	Trips string `json:"expanded_trips"`
	KM    string `json:"trip_km"`
}

type Page struct {
	Partial   bool            `json:"partial"`
	TimeBasis string          `json:"time_basis"`
	Scope     string          `json:"scope"`
	Warnings  []string        `json:"warnings"`
	Audit     Audit           `json:"audit"`
	Zones     []Zone          `json:"zones"`
	Selection Selection       `json:"selection"`
	Reported  *ReportedTotals `json:"reported_totals,omitempty" jsonschema:"Sum over all reported cells matching the selection before pagination. Missing cells remain unknown. Omitted on prefix samples and empty selections."`
	Rows      []Cell          `json:"rows"`
	Next      int             `json:"next_offset,omitempty"`
}
type Evidence struct {
	Attribution string   `json:"attribution"`
	License     string   `json:"license_url"`
	Method      string   `json:"method_url"`
	Transform   string   `json:"transform"`
	Inputs      Manifest `json:"inputs"`
	Range       string   `json:"trip_byte_range,omitempty"`
	Query       Request  `json:"query"`
	QueryHash   string   `json:"query_sha256"`
	OutputHash  string   `json:"output_sha256"`
}
type Result struct {
	Page
	Evidence Evidence `json:"evidence"`
}

func bad(msg string) error { return &snapshot.Error{Code: "invalid_request", Message: msg} }

var hour = regexp.MustCompile(`^([01][0-9]|2[0-3])$`)

// The index stores canonical decimals. A cell can exceed the raw input
// field width after summing strata, so parse fixed-point totals as int64.
func addMeasure(sum *int64, value string) bool {
	whole, fraction, ok := strings.Cut(value, ".")
	if !ok || len(fraction) != 3 {
		return false
	}
	n, err := strconv.ParseInt(whole+fraction, 10, 64)
	if err != nil || n < 0 || decimal(n) != value || n > math.MaxInt64-*sum {
		return false
	}
	*sum += n
	return true
}

func Read(ctx context.Context, root string, q Request) (Result, error) {
	if q.Offset < 0 || q.Limit < 1 || q.Limit > 20 || q.Period != "" && !hour.MatchString(q.Period) {
		return Result{}, bad("invalid flow page or departure hour")
	}
	idx, err := load(ctx, root, q.SnapshotID)
	if err != nil {
		return Result{}, err
	}
	page := Page{Partial: idx.Inputs.partial(), TimeBasis: "Source departure hour (timezone and DST unspecified)",
		Scope:    "Spain residents, trips over 500 m with both endpoints in the selected municipality, including within-zone trips.",
		Warnings: []string{"District estimates cannot locate venues or visits. Missing cells have unknown volume. Withheld demographic labels do not invalidate the weights."},
		Zones:    idx.Zones, Audit: idx.Audit, Rows: []Cell{}}
	evidence := Evidence{Attribution: "Basado en datos abiertos MITMA — " + base, License: license, Method: method, Transform: transform, Inputs: idx.Inputs, Query: q}
	if idx.Inputs.Synthetic {
		evidence.Attribution = "Synthetic fixture"
	}
	if page.Partial {
		page.Warnings = append(page.Warnings, "Incomplete gzip prefix. Even present cells can lack later strata. Do not use for daily totals, coverage estimates or comparisons.")
		evidence.Range = idx.Inputs.Trips.byteRange()
	}
	var trips, km int64
	for _, c := range idx.Cells {
		if q.Origin != "" && c.Origin != q.Origin || q.Destination != "" && c.Destination != q.Destination || q.Period != "" && c.Period != q.Period {
			continue
		}
		s := &page.Selection
		if s.Cells >= q.Offset && len(page.Rows) < q.Limit {
			page.Rows = append(page.Rows, c)
		}
		s.Cells++
		s.SourceRows += c.Rows
		switch {
		case c.Rows > 0:
			s.WithRows++
			if !page.Partial && (!addMeasure(&trips, c.Trips) || !addMeasure(&km, c.KM)) {
				return Result{}, &snapshot.Error{Code: "invalid_snapshot", Message: "invalid flow measures in index"}
			}
		case c.Status == "excluded_zone":
			s.Excluded++
		default:
			s.Absent++
		}
	}
	if page.Selection.Cells == 0 || q.Offset >= page.Selection.Cells {
		return Result{}, bad("unknown district or offset outside selection")
	}
	if !page.Partial && page.Selection.WithRows > 0 {
		page.Reported = &ReportedTotals{Trips: decimal(trips), KM: decimal(km)}
	}
	if q.Offset+len(page.Rows) < page.Selection.Cells {
		page.Next = q.Offset + len(page.Rows)
	}
	b, _ := json.Marshal(q)
	evidence.QueryHash = snapshot.Hash(b)
	b, err = json.Marshal(page)
	if err != nil {
		return Result{}, err
	}
	evidence.OutputHash = snapshot.Hash(b)
	return Result{page, evidence}, nil
}
