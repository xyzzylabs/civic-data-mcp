// Command civic-freeze binds an operator's explicit monthly assignments to
// verified measurement and quality exports. It never releases a measurement.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/research"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const zone = "Europe/Madrid"

var roles = []string{"development", "withheld", "history", "candidate"}

type assignment struct {
	Month string `json:"month"`
	Role  string `json:"role"`
}

type plan struct {
	Schema  string       `json:"schema"`
	Dataset string       `json:"dataset_sha256"`
	Quality string       `json:"quality_sha256"`
	Months  []assignment `json:"months"`
}

type counts struct {
	Hours      int `json:"hours"`
	Rows       int `json:"cell_hours"`
	Empty      int `json:"empty_cell_hours"`
	Joint      int `json:"both_usable_cell_hours"`
	BothHours  int `json:"both_usable_hours"`
	NoiseGap   int `json:"noise_gap_hours"`
	BikeGap    int `json:"bicing_gap_hours"`
	Events     int `json:"citybikes_hours"`
	Unresolved int `json:"unresolved_bike_hours"`
	Strict     int `json:"xema_strict_hours"`
	Checked    int `json:"xema_checked_hours"`
}

func (n *counts) add(c counts) {
	n.Hours += c.Hours
	n.Rows += c.Rows
	n.Empty += c.Empty
	n.Joint += c.Joint
	n.BothHours += c.BothHours
	n.NoiseGap += c.NoiseGap
	n.BikeGap += c.BikeGap
	n.Events += c.Events
	n.Unresolved += c.Unresolved
	n.Strict += c.Strict
	n.Checked += c.Checked
}

type month struct {
	assignment
	From  int    `json:"from"`
	Start string `json:"from_utc"`
	Until string `json:"until_utc"`
	Panel string `json:"panel_sha256"`
	counts
	Missing   map[string]string          `json:"missing,omitempty"`
	NoiseGaps []research.Gap             `json:"noise_gaps,omitempty"`
	BikeGaps  []research.Gap             `json:"bicing_gaps,omitempty"`
	Districts []research.QualityDistrict `json:"districts"`
}

type summary struct {
	Role   string   `json:"role"`
	Months []string `json:"months"`
	counts
}

type freeze struct {
	Schema   string `json:"schema"`
	Usage    string `json:"usage"`
	Plan     string `json:"plan_sha256"`
	Dataset  string `json:"dataset_sha256"`
	Index    string `json:"index_sha256"`
	Quality  string `json:"quality_sha256"`
	Evidence string `json:"quality_evidence_sha256"`
	Boundary string `json:"boundary_sha256"`
	Zone     string `json:"timezone"`
	Cells    int    `json:"cells"`
	counts
	Months []month   `json:"months"`
	Roles  []summary `json:"roles"`
}

func parsePlan(b []byte) (plan, error) {
	var p plan
	bad := errors.New("expected a research-partitions/v1 plan with trusted digests and one role for every consecutive month")
	if !tabular.UniqueJSON(b) || json.Unmarshal(b, &p) != nil || p.Schema != "research-partitions/v1" ||
		!snapshot.DigestPattern.MatchString(p.Dataset) || !snapshot.DigestPattern.MatchString(p.Quality) || len(p.Months) < 1 || len(p.Months) > 24 {
		return plan{}, bad
	}
	// Require exact field names and no extra metadata, even if a parser would ignore it.
	canonical, e := json.Marshal(p)
	var input, expected any
	if e != nil || json.Unmarshal(b, &input) != nil || json.Unmarshal(canonical, &expected) != nil || !reflect.DeepEqual(input, expected) {
		return plan{}, bad
	}
	next := ""
	for _, a := range p.Months {
		_, end, e := snapshot.Month(a.Month, zone)
		if e != nil || next != "" && a.Month != next || !slices.Contains(roles, a.Role) {
			return plan{}, bad
		}
		next = end.Format("2006-01")
	}
	return p, nil
}

// Gaps are elapsed UTC intervals. Missing publication months must still
// account for every elapsed hour, including a repeated local clock hour.
func gapHours(s research.Stats, start, end time.Time) (int, error) {
	total := 0
	cursor := start
	for _, g := range s.Gaps {
		a, e1 := time.Parse(time.RFC3339, g.From)
		b, e2 := time.Parse(time.RFC3339, g.Until)
		if e1 != nil || e2 != nil || a.UTC().Format(time.RFC3339) != g.From || b.UTC().Format(time.RFC3339) != g.Until ||
			a.Before(cursor) || !b.After(a) || b.After(end) || a.Sub(start)%time.Hour != 0 || b.Sub(start)%time.Hour != 0 {
			return 0, errors.New("invalid or overlapping hourly gaps")
		}
		total += int(b.Sub(a) / time.Hour)
		cursor = b
	}
	if s.Occupied != int(end.Sub(start)/time.Hour)-total || s.UsableHours < 0 || s.UsableHours > s.Occupied {
		return 0, errors.New("occupied hours disagree with gaps")
	}
	return total, nil
}

func align(a assignment, from, cells int, m research.MonthStats, q research.QualityPeriod) (month, error) {
	start, end, e := snapshot.Month(a.Month, zone)
	if e != nil || m.Month != a.Month || q.Period != a.Month || q.Hours != m.Hours || m.Hours != int(end.Sub(start)/time.Hour) ||
		len(m.Files) == 0 || m.Files[0].Kind != "panel" || m.Files[0].Rows != m.CellHours || m.CellHours != cells*m.Hours {
		return month{}, errors.New("incomplete or misaligned monthly partition")
	}
	ng, e := gapHours(m.Noise, start, end)
	if e != nil {
		return month{}, e
	}
	bg, e := gapHours(m.Bicing, start, end)
	if e != nil {
		return month{}, e
	}
	n, rows, both := 0, 0, 0
	for _, d := range q.Districts {
		n += d.Cells
		rows += d.CellHours
		both += d.Both
	}
	if n != cells || rows != m.CellHours || both != m.BothUsableCellHours ||
		q.Bicing != m.Bicing.Occupied || q.Events+q.Unresolved != bg || m.EmptyCellHours < 0 || m.EmptyCellHours > rows-both ||
		m.BothUsableHours < 0 || m.BothUsableHours > min(m.Noise.UsableHours, m.Bicing.UsableHours) || both > m.BothUsableHours*cells {
		return month{}, errors.New("district, network and panel counts disagree")
	}
	return month{assignment: a, From: from, Start: start.UTC().Format(time.RFC3339), Until: end.UTC().Format(time.RFC3339), Panel: m.Files[0].SHA,
		counts: counts{Hours: m.Hours, Rows: rows, Empty: m.EmptyCellHours, Joint: both, BothHours: m.BothUsableHours,
			NoiseGap: ng, BikeGap: bg, Events: q.Events, Unresolved: q.Unresolved, Strict: q.Strict, Checked: q.Checked},
		Missing: m.Missing, NoiseGaps: m.Noise.Gaps, BikeGaps: m.Bicing.Gaps, Districts: q.Districts}, nil
}

func assemble(p plan, digest string, d research.Dataset, quality func(string) (research.QualityResult, error)) (freeze, error) {
	if d.ID != p.Dataset || len(p.Months) != len(d.Months) {
		return freeze{}, errors.New("plan must cover the entire pinned dataset")
	}
	all, e := quality("all")
	if e != nil {
		return freeze{}, e
	}
	if all.Dataset != p.Dataset || all.ID != p.Quality || all.Hours != d.Hours {
		return freeze{}, errors.New("quality document belongs to a different export")
	}
	f := freeze{Schema: "research-freeze/v1", Usage: "operator_rehearsal_only", Plan: digest, Dataset: p.Dataset, Quality: p.Quality, Evidence: all.Evidence,
		Index: d.IndexID, Boundary: d.BoundarySHA, Zone: zone, Cells: d.Cells}
	totals := map[string]summary{}
	for i, a := range p.Months {
		q, e := quality(a.Month)
		if e != nil {
			return freeze{}, e
		}
		if q.QualityIDs != all.QualityIDs || q.ID != all.ID {
			return freeze{}, errors.New("changed quality document")
		}
		m, e := align(a, f.Hours, d.Cells, d.Months[i], q.QualityPeriod)
		if e != nil {
			return freeze{}, fmt.Errorf("%s: %w", a.Month, e)
		}
		f.Months = append(f.Months, m)
		f.add(m.counts)
		group := totals[a.Role]
		group.Role = a.Role
		group.Months = append(group.Months, a.Month)
		group.add(m.counts)
		totals[a.Role] = group
	}
	if f.Hours != d.Hours || f.Rows != d.CellHours {
		return freeze{}, errors.New("incomplete partition coverage")
	}
	for _, role := range roles {
		if group, ok := totals[role]; ok {
			f.Roles = append(f.Roles, group)
		}
	}
	return f, nil
}

func build(ctx context.Context, store, qualityStore string, raw []byte) (freeze, error) {
	p, e := parsePlan(raw)
	if e != nil {
		return freeze{}, e
	}
	d, e := research.Verify(ctx, store, p.Dataset)
	if e != nil {
		return freeze{}, e
	}
	return assemble(p, snapshot.Hash(raw), d, func(period string) (research.QualityResult, error) {
		return research.Quality(ctx, qualityStore, research.QualityRequest{ID: p.Quality, Period: period})
	})
}
