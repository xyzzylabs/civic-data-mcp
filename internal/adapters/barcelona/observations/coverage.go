// Package observations reads verified noise and bike observations and reconstructs
// offline receipts. It can be embedded in the combined service or run independently.
package observations

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/hourly"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	operation = "get_coverage/v1"
	rule      = "An installation-hour is occupied by at least one finite numeric minute value. Count all keyed numeric rows, including repeated (ID, instant) keys. Use [start,end) and elapsed hours."
	ceiling   = "Distinct reporting IDs in this window multiplied by elapsed hours. Eligibility beyond reporting IDs is unknown."
)

type Request = hourly.Request
type Lookup = hourly.Lookup

type Exclusions struct {
	OutsideWindow int `json:"outside_window"`
	MissingID     int `json:"missing_id"`
	MissingValue  int `json:"missing_value"`
	InvalidValue  int `json:"invalid_value"`
}

type FreshCoverage struct {
	Rows            int `json:"rows"`
	ReportingIDs    int `json:"reporting_ids"`
	OccupiedHours   int `json:"occupied_hours"`
	OccupiedIDHours int `json:"occupied_id_hours"`
	PossibleIDHours int `json:"possible_id_hours"`
	DuplicateRows   int `json:"duplicate_rows"`
}

type Coverage struct {
	Fresh           *FreshCoverage     `json:"fresh,omitempty"`
	Quality         *bicing.Quality    `json:"quality,omitempty"`
	ImportExcluded  *snapshot.Excluded `json:"import_excluded,omitempty"`
	Version         string             `json:"version"`
	SnapshotID      string             `json:"snapshot_id"`
	EvidenceID      string             `json:"evidence_id"`
	Request         Request            `json:"request"`
	Rows            int                `json:"rows"`
	ReportingIDs    int                `json:"reporting_ids"`
	OccupiedHours   int                `json:"occupied_hours"`
	Hours           int                `json:"hours"`
	OccupiedIDHours int                `json:"occupied_id_hours"`
	PossibleIDHours int                `json:"possible_id_hours"`
	MissingIDHours  int                `json:"missing_id_hours"`
	DuplicateRows   int                `json:"duplicate_rows"`
	Excluded        Exclusions         `json:"excluded"`
	Clock           snapshot.Clock     `json:"clock" jsonschema:"Full source clock diagnostics before request filters"`
	Freshness       string             `json:"freshness"`
	Unit            string             `json:"unit"`
	Rule            string             `json:"coverage_rule"`
	Denominator     string             `json:"denominator"`
	Warnings        []string           `json:"warnings"`
}

type Receipt struct {
	Version      string             `json:"version"`
	SnapshotID   string             `json:"snapshot_id"`
	EvidenceID   string             `json:"evidence_id"`
	Source       snapshot.Manifest  `json:"source,omitzero"`
	ResultSHA256 string             `json:"result_sha256"`
	Result       *Coverage          `json:"result,omitempty"`
	History      *History           `json:"history,omitempty"`
	StatusSource *snapshot.Manifest `json:"status_source,omitempty"`
}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

func Boundary(s string, loc *time.Location) (time.Time, error) {
	return hourly.Boundary(s, loc)
}

func loadCoverage(root, id string) (snapshot.Manifest, []snapshot.Hour, *bicing.Status, error) {
	m, b, err := snapshot.LoadIndex(root, id)
	if err != nil {
		return m, nil, nil, err
	}
	if m.Transform == bicing.StatusVersion {
		s, err := bicing.DecodeStatus(m, b)
		if err != nil {
			return m, nil, nil, err
		}
		return m, s.Hours, s, nil
	}
	if m.Transform == weather.PortVersion || m.Transform == weather.Version || m.Transform == weather.PowerVersion {
		return m, nil, nil, fail("unsupported_edition", "use get_weather_coverage for hourly weather")
	}
	if m.Transform == bicing.LocationVersion {
		return m, nil, nil, fail("unsupported_edition", "use get_station_history for station coordinates")
	}
	_, hours, err := snapshot.DecodeHours(m, b)
	return m, hours, nil, err
}

func GetCoverage(ctx context.Context, root string, q Request) (Coverage, error) {
	if err := ctx.Err(); err != nil {
		return Coverage{}, err
	}
	if q.Grain != "hour" {
		return Coverage{}, fail("invalid_request", "only hour grain is supported")
	}
	m, hours, status, err := loadCoverage(root, q.SnapshotID)
	if err != nil {
		return Coverage{}, err
	}
	if err := ctx.Err(); err != nil {
		return Coverage{}, err
	}
	start, a, b, err := CoverageRange(q, m)
	if err != nil {
		return Coverage{}, err
	}
	return *calculate(q.SnapshotID, m, hours, status, start, a, b).Result, nil
}

func CoverageRange(q Request, m snapshot.Manifest) (time.Time, int, int, error) {
	return hourly.CoverageRange(q, m)
}

const LocatorSuffix = hourly.LocatorSuffix

var locator = regexp.MustCompile("^ev1" + LocatorSuffix)

// GetEvidence accepts only loc1 and ev1 locators. Other modules' receipts
// never cause a snapshot lookup here.
func GetEvidence(ctx context.Context, root string, q Lookup) (Receipt, error) {
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if len(q.EvidenceID) > 2048 {
		return Receipt{}, fail("evidence_unavailable", "invalid or unknown evidence ID")
	}
	if strings.HasPrefix(q.EvidenceID, "loc1.") {
		return historyEvidence(root, q.EvidenceID)
	}
	parts := locator.FindStringSubmatch(q.EvidenceID)
	invalid := fail("evidence_unavailable", "invalid or unknown evidence ID")
	if parts == nil {
		return Receipt{}, invalid
	}
	m, hours, status, err := loadCoverage(root, parts[1])
	if err != nil {
		return Receipt{}, err
	}
	a, _ := strconv.Atoi(parts[2])
	b, _ := strconv.Atoi(parts[3])
	if a >= b || b > len(hours) {
		return Receipt{}, invalid
	}
	start, _, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return Receipt{}, err
	}
	r := calculate(parts[1], m, hours, status, start, a, b)
	if r.EvidenceID != q.EvidenceID {
		return Receipt{}, invalid
	}
	return r, nil
}

func calculate(id string, m snapshot.Manifest, hours []snapshot.Hour, status *bicing.Status, start time.Time, a, b int) Receipt {
	at := func(i int) string { return start.Add(time.Hour * time.Duration(i)).Format(time.RFC3339) }
	v := Coverage{
		Version: operation, SnapshotID: id,
		Request: Request{SnapshotID: id, Start: at(a), End: at(b), Timezone: m.Timezone, Grain: "hour"},
		Hours:   b - a, Clock: m.Clock, Freshness: "unknown: no independent report-time field",
		Rule: rule, Denominator: ceiling, Unit: "installation-hour",
		Warnings: []string{"Hourly presence does not imply complete minutes, valid calibration or spatial coverage.", "Clock diagnostics cover the full source file."},
	}
	seen := map[string]bool{}
	var c snapshot.Counts
	for _, h := range hours[a:b] {
		c.Add(h.Counts)
		if len(h.IDs) > 0 {
			v.OccupiedHours++
		}
		v.OccupiedIDHours += len(h.IDs)
		for _, key := range h.IDs {
			seen[key] = true
		}
	}
	v.Rows = c.Rows
	v.DuplicateRows = c.DuplicateRows
	v.Excluded = Exclusions{m.Clock.Total - c.Total(), c.MissingID, c.MissingValue, c.InvalidValue}
	v.ReportingIDs = len(seen)
	v.PossibleIDHours = len(seen) * v.Hours
	v.MissingIDHours = v.PossibleIDHours - v.OccupiedIDHours
	if status != nil {
		v.Unit = "station-hour"
		v.Rule = "At least one keyed status update per station per elapsed hour in [start,end), including repeated keys."
		v.Denominator = "Reporting station IDs in this window multiplied by elapsed hours. Fresh counts use the same ceiling."
		v.Freshness = "IN_SERVICE and 0 <= last_updated - last_reported <= 900 seconds."
		v.Warnings = []string{"Station inventory does not count trips. Hourly presence can hide gaps.", "Clock and import exclusions cover the full file. Inventory diagnostics may overlap freshness exclusions."}
		v.ImportExcluded = m.Excluded
		v.Excluded.OutsideWindow = m.Counts.Rows - c.Rows
		v.Fresh = &FreshCoverage{PossibleIDHours: v.PossibleIDHours}
		v.Quality = &bicing.Quality{}
		freshIDs := map[string]bool{}
		for i := a; i < b; i++ {
			h := status.Fresh[i]
			v.Fresh.Rows += h.Counts.Rows
			v.Fresh.DuplicateRows += h.Counts.DuplicateRows
			if len(h.IDs) > 0 {
				v.Fresh.OccupiedHours++
			}
			v.Fresh.OccupiedIDHours += len(h.IDs)
			for _, id := range h.IDs {
				freshIDs[id] = true
			}
			v.Quality.Add(status.Quality[i])
		}
		v.Fresh.ReportingIDs = len(freshIDs)
		if v.Quality.NegativeBikeType > 0 {
			v.Warnings = append(v.Warnings, "Negative electric-bike components are flagged. Negative total inventories count as missing.")
		}
		if v.Quality.Mismatch > 0 {
			v.Warnings = append(v.Warnings, "Some reported bike totals disagree with their type breakdown. Totals were retained.")
		}
	}
	if m.Input.Synthetic {
		v.Warnings = append(v.Warnings, "Synthetic test fixture. No publisher measurements.")
	}
	if v.ReportingIDs == 0 {
		v.Warnings = append(v.Warnings, "No reporting IDs in this window. A coverage fraction is undefined.")
	}
	if v.DuplicateRows > 0 && status == nil {
		v.Warnings = append(v.Warnings, "Repeated timestamp keys may contain different levels.")
	}
	// The preimage has an empty evidence_id. Snapshot ID binds the full
	// source, processing versions and index. No wall clock enters the digest.
	encoded, _ := json.Marshal(v)
	digest := snapshot.Hash(encoded)
	v.EvidenceID = fmt.Sprintf("ev1.%s.%d.%d.%s", id, a, b, digest)
	return Receipt{Version: "get_evidence/v1", SnapshotID: id, EvidenceID: v.EvidenceID, Source: m, ResultSHA256: digest, Result: &v}
}
