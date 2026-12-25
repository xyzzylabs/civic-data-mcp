// Package service defines the shared CLI and MCP operations.
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/bicing"
	fusion "github.com/xyzzylabs/civic-data-mcp/internal/layers"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/weather"
)

const (
	Version   = "0.29.0"
	operation = "get_coverage/v1"
	rule      = "An installation-hour is occupied by at least one finite numeric minute value. Count all keyed numeric rows, including repeated (ID, instant) keys. Use [start,end) and elapsed hours."
	ceiling   = "Distinct reporting IDs in this window multiplied by elapsed hours. Eligibility beyond reporting IDs is unknown."
)

type Request struct {
	SnapshotID string `json:"snapshot_id" jsonschema:"SHA-256 ID from local import"`
	Start      string `json:"start" jsonschema:"Inclusive whole hour in RFC3339 with the named zone's offset"`
	End        string `json:"end" jsonschema:"Exclusive whole hour in RFC3339 with the named zone's offset"`
	Timezone   string `json:"timezone" jsonschema:"Source IANA time zone"`
	Grain      string `json:"grain" jsonschema:"hour"`
}

type Lookup struct {
	EvidenceID string `json:"evidence_id" jsonschema:"Opaque ID from a local verified result"`
}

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
	Flows           *FlowResult         `json:"mobility_flows,omitempty"`
	Traffic         *TrafficResult      `json:"traffic,omitempty"`
	Gauges          *GaugeResult        `json:"mobility_gauges,omitempty"`
	Diff            *DiffResult         `json:"diff,omitempty"`
	Join            *fusion.Result      `json:"join,omitempty"`
	Data            *DataPage           `json:"data,omitempty"`
	Description     *Description        `json:"description,omitempty"`
	Comparison      *Comparison         `json:"comparison,omitempty"`
	WeatherCoverage *WeatherCoverage    `json:"weather_coverage,omitempty"`
	Spatial         *Spatial            `json:"spatial,omitempty"`
	Additional      []snapshot.Snapshot `json:"additional_sources,omitempty"`
	Version         string              `json:"version"`
	SnapshotID      string              `json:"snapshot_id"`
	EvidenceID      string              `json:"evidence_id"`
	Source          snapshot.Manifest   `json:"source,omitzero"`
	ResultSHA256    string              `json:"result_sha256"`
	Result          *Coverage           `json:"result,omitempty"`
	History         *History            `json:"history,omitempty"`
	StatusSource    *snapshot.Manifest  `json:"status_source,omitempty"`
}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

func boundary(s string, loc *time.Location) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil || t.Minute() != 0 || t.Second() != 0 || t.Nanosecond() != 0 || s != t.In(loc).Format(time.RFC3339) {
		return time.Time{}, fail("invalid_request", "expected whole-hour RFC3339 timestamp with the source zone's offset")
	}
	return t.In(loc), nil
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

func GetCoverage(root string, q Request) (Coverage, error) {
	if q.Grain != "hour" {
		return Coverage{}, fail("invalid_request", "only hour grain is supported")
	}
	m, hours, status, err := loadCoverage(root, q.SnapshotID)
	if err != nil {
		return Coverage{}, err
	}
	start, a, b, err := coverageRange(q, m)
	if err != nil {
		return Coverage{}, err
	}
	return *calculate(q.SnapshotID, m, hours, status, start, a, b).Result, nil
}

func coverageRange(q Request, m snapshot.Manifest) (time.Time, int, int, error) {
	if q.Grain != "hour" {
		return time.Time{}, 0, 0, fail("invalid_request", "only hour grain is supported")
	}
	if q.Timezone != m.Timezone {
		return time.Time{}, 0, 0, fail("invalid_request", "expected source timezone")
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return time.Time{}, 0, 0, err
	}
	a, err := boundary(q.Start, start.Location())
	if err != nil {
		return time.Time{}, 0, 0, err
	}
	b, err := boundary(q.End, start.Location())
	if err != nil {
		return time.Time{}, 0, 0, err
	}
	if !a.Before(b) {
		return time.Time{}, 0, 0, fail("invalid_request", "end must follow start")
	}
	if a.Before(start) || b.After(end) {
		return time.Time{}, 0, 0, fail("outside_coverage", "window outside the pinned month")
	}
	return start, int(a.Sub(start) / time.Hour), int(b.Sub(start) / time.Hour), nil
}

// Encode the two hour offsets in the locator. This makes evidence resolvable
// across processes without writes, a database or a mutable receipt cache.
const locatorSuffix = `\.([0-9a-f]{64})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9a-f]{64})$`

var locator = regexp.MustCompile("^ev1" + locatorSuffix)
var weatherLocator = regexp.MustCompile("^wx1" + locatorSuffix)

func GetEvidence(root string, q Lookup) (Receipt, error) {
	return getEvidenceContext(context.Background(), root, q)
}

func getEvidenceContext(ctx context.Context, root string, q Lookup) (Receipt, error) {
	if strings.HasPrefix(q.EvidenceID, "mob1.") {
		return mobilityEvidence(ctx, root, q.EvidenceID)
	}
	if strings.HasPrefix(q.EvidenceID, "dif1.") {
		return diffEvidence(root, q.EvidenceID)
	}
	if strings.HasPrefix(q.EvidenceID, "jn1.") {
		return joinEvidence(root, q.EvidenceID)
	}
	if strings.HasPrefix(q.EvidenceID, "ds1.") || strings.HasPrefix(q.EvidenceID, "tbl1.") {
		return sourceEvidence(root, q.EvidenceID)
	}
	if strings.HasPrefix(q.EvidenceID, "cmp1.") {
		return comparisonEvidence(root, q.EvidenceID)
	}
	if strings.HasPrefix(q.EvidenceID, "wx1.") {
		return weatherEvidence(root, q.EvidenceID)
	}
	if strings.HasPrefix(q.EvidenceID, "geo1.") {
		return spatialEvidence(root, q.EvidenceID)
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
		Version: operation, SnapshotID: id, Request: Request{id, at(a), at(b), m.Timezone, "hour"},
		Hours: b - a, Clock: m.Clock, Freshness: "unknown: no independent report-time field",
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
