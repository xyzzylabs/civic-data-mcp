// Package service defines the shared CLI and MCP operations.
package service

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

const (
	Version   = "0.1.0"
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
	EvidenceID string `json:"evidence_id" jsonschema:"Opaque ID returned by get_coverage"`
}

type Exclusions struct {
	OutsideWindow int `json:"outside_window"`
	MissingID     int `json:"missing_id"`
	MissingValue  int `json:"missing_value"`
	InvalidValue  int `json:"invalid_value"`
}

type Coverage struct {
	Version         string         `json:"version"`
	SnapshotID      string         `json:"snapshot_id"`
	EvidenceID      string         `json:"evidence_id"`
	Request         Request        `json:"request"`
	Rows            int            `json:"rows"`
	ReportingIDs    int            `json:"reporting_ids"`
	OccupiedHours   int            `json:"occupied_hours"`
	Hours           int            `json:"hours"`
	OccupiedIDHours int            `json:"occupied_id_hours"`
	PossibleIDHours int            `json:"possible_id_hours"`
	MissingIDHours  int            `json:"missing_id_hours"`
	DuplicateRows   int            `json:"duplicate_rows"`
	Excluded        Exclusions     `json:"excluded"`
	Clock           snapshot.Clock `json:"clock" jsonschema:"Full source clock diagnostics before request filters"`
	Freshness       string         `json:"freshness"`
	Unit            string         `json:"unit"`
	Rule            string         `json:"coverage_rule"`
	Denominator     string         `json:"denominator"`
	Warnings        []string       `json:"warnings"`
}

type Receipt struct {
	Version      string            `json:"version"`
	SnapshotID   string            `json:"snapshot_id"`
	EvidenceID   string            `json:"evidence_id"`
	Source       snapshot.Manifest `json:"source"`
	ResultSHA256 string            `json:"result_sha256"`
	Result       Coverage          `json:"result"`
}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

func boundary(s string, loc *time.Location) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil || t.Minute() != 0 || t.Second() != 0 || t.Nanosecond() != 0 || s != t.In(loc).Format(time.RFC3339) {
		return time.Time{}, fail("invalid_request", "expected whole-hour RFC3339 timestamp with the source zone's offset")
	}
	return t, nil
}

func GetCoverage(root string, q Request) (Coverage, error) {
	if q.Grain != "hour" {
		return Coverage{}, fail("invalid_request", "only hour grain is supported")
	}
	m, hours, err := snapshot.Load(root, q.SnapshotID)
	if err != nil {
		return Coverage{}, err
	}
	if q.Timezone != m.Timezone {
		return Coverage{}, fail("invalid_request", "expected source timezone")
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return Coverage{}, err
	}
	a, err := boundary(q.Start, start.Location())
	if err != nil {
		return Coverage{}, err
	}
	b, err := boundary(q.End, start.Location())
	if err != nil {
		return Coverage{}, err
	}
	if !a.Before(b) {
		return Coverage{}, fail("invalid_request", "end must follow start")
	}
	if a.Before(start) || b.After(end) {
		return Coverage{}, fail("outside_coverage", "window outside the pinned month")
	}
	return calculate(q.SnapshotID, m, hours, start, int(a.Sub(start)/time.Hour), int(b.Sub(start)/time.Hour)).Result, nil
}

// Encode the two hour offsets in the locator. This makes evidence resolvable
// across processes without writes, a database or a mutable receipt cache.
var locator = regexp.MustCompile(`^ev1\.([0-9a-f]{64})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9a-f]{64})$`)

func GetEvidence(root string, q Lookup) (Receipt, error) {
	parts := locator.FindStringSubmatch(q.EvidenceID)
	invalid := fail("evidence_unavailable", "invalid or unknown evidence ID")
	if parts == nil {
		return Receipt{}, invalid
	}
	m, hours, err := snapshot.Load(root, parts[1])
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
	r := calculate(parts[1], m, hours, start, a, b)
	if r.EvidenceID != q.EvidenceID {
		return Receipt{}, invalid
	}
	return r, nil
}

func calculate(id string, m snapshot.Manifest, hours []snapshot.Hour, start time.Time, a, b int) Receipt {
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
	if m.Input.Synthetic {
		v.Warnings = append(v.Warnings, "Synthetic test fixture. No publisher measurements.")
	}
	if v.ReportingIDs == 0 {
		v.Warnings = append(v.Warnings, "No reporting IDs in this window. A coverage fraction is undefined.")
	}
	if v.DuplicateRows > 0 {
		v.Warnings = append(v.Warnings, "Repeated timestamp keys may contain different levels.")
	}
	// The preimage has an empty evidence_id. Snapshot ID binds the full
	// source, processing versions and index. No wall clock enters the digest.
	encoded, _ := json.Marshal(v)
	digest := snapshot.Hash(encoded)
	v.EvidenceID = fmt.Sprintf("ev1.%s.%d.%d.%s", id, a, b, digest)
	return Receipt{"get_evidence/v1", id, v.EvidenceID, m, digest, v}
}
