package research

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const QualityPeriodPattern = "^(all|[0-9]{4}(-(0[1-9]|1[0-2]))?)$"

var qualityPeriod = regexp.MustCompile(QualityPeriodPattern)

type QualityRequest struct {
	ID     string `json:"quality_sha256" jsonschema:"Operator-issued SHA-256 of the quality report."`
	Period string `json:"period" jsonschema:"all, YYYY or YYYY-MM in Europe/Madrid."`
}
type QualityDistrict struct {
	Code           string `json:"code"`
	Name           string `json:"name"`
	Cells          int    `json:"cells"`
	CellHours      int    `json:"cell_hours"`
	Noise          int    `json:"noise_usable"`
	Bicing         int    `json:"bicing_usable"`
	Both           int    `json:"both_usable"`
	Strict         int    `json:"both_strict_weather"`
	Checked        int    `json:"both_checked_weather"`
	Secondary      int    `json:"secondary_cells"`
	SecondaryNoise int    `json:"secondary_with_noise"`
}
type QualityPeriod struct {
	Period     string            `json:"period"`
	Hours      int               `json:"hours"`
	Bicing     int               `json:"bicing_hours"`
	Events     int               `json:"citybikes_hours"`
	Unresolved int               `json:"unresolved_bike_hours"`
	Strict     int               `json:"xema_strict_hours"`
	Checked    int               `json:"xema_checked_hours"`
	Observed   int               `json:"observed_or_port_hours"`
	Power      int               `json:"power_hours"`
	Districts  []QualityDistrict `json:"districts"`
}
type QualityIDs struct {
	Schema   string `json:"schema"`
	Dataset  string `json:"dataset_sha256"`
	Evidence string `json:"evidence_sha256"`
}
type qualityReport struct {
	QualityIDs
	Periods []QualityPeriod `json:"periods"`
}
type QualityResult struct {
	ID string `json:"quality_sha256"`
	QualityIDs
	QualityPeriod
	Caution string `json:"caution"`
}

func (p QualityPeriod) valid() bool {
	if !qualityPeriod.MatchString(p.Period) || p.Hours < 1 || p.Hours > 18000 || len(p.Districts) != 10 {
		return false
	}
	for _, n := range []int{p.Bicing, p.Events, p.Unresolved, p.Strict, p.Checked, p.Observed, p.Power} {
		if n < 0 || n > p.Hours {
			return false
		}
	}
	if p.Bicing+p.Events+p.Unresolved != p.Hours || p.Strict > p.Checked || p.Checked > p.Observed {
		return false
	}
	slices.SortFunc(p.Districts, func(a, b QualityDistrict) int { return strings.Compare(a.Code, b.Code) })
	cells := 0
	for i, d := range p.Districts {
		if d.Code != fmt.Sprintf("%02d", i+1) || strings.TrimSpace(d.Name) == "" || len(d.Name) > 160 || strings.IndexFunc(d.Name, unicode.IsControl) >= 0 ||
			d.Cells < 1 || d.Cells > 4000 || d.CellHours != d.Cells*p.Hours {
			return false
		}
		cells += d.Cells
		for _, n := range []int{d.Noise, d.Bicing, d.Both, d.Strict, d.Checked, d.Secondary, d.SecondaryNoise} {
			if n < 0 || n > d.CellHours {
				return false
			}
		}
		// Secondary events are restricted to primary gaps. All counts here are cell-hours.
		if d.Bicing > p.Bicing*d.Cells || d.Secondary > p.Events*d.Cells ||
			d.Both > min(d.Bicing, d.Noise) || d.SecondaryNoise > min(d.Noise-d.Both, d.Secondary) ||
			d.Bicing+d.Noise-d.Both+d.Secondary-d.SecondaryNoise > d.CellHours ||
			d.Strict > d.Checked || d.Checked > d.Both || d.Strict > p.Strict*d.Cells || d.Checked > p.Checked*d.Cells ||
			d.Checked-d.Strict > (p.Checked-p.Strict)*d.Cells || d.Both-d.Checked > (p.Hours-p.Checked)*d.Cells {
			return false
		}
	}
	return cells <= 4000
}

// add combines only complete validated months, retaining fixed district identities.
func (a *QualityPeriod) add(month QualityPeriod, label string) bool {
	if a.Period == "" {
		*a = month
		a.Period = label
		a.Districts = slices.Clone(month.Districts)
		return true
	}
	a.Hours += month.Hours
	a.Bicing += month.Bicing
	a.Events += month.Events
	a.Unresolved += month.Unresolved
	a.Strict += month.Strict
	a.Checked += month.Checked
	a.Observed += month.Observed
	a.Power += month.Power
	for i, m := range month.Districts {
		d := &a.Districts[i]
		if d.Code != m.Code || d.Name != m.Name || d.Cells != m.Cells {
			return false
		}
		d.CellHours += m.CellHours
		d.Noise += m.Noise
		d.Bicing += m.Bicing
		d.Both += m.Both
		d.Strict += m.Strict
		d.Checked += m.Checked
		d.Secondary += m.Secondary
		d.SecondaryNoise += m.SecondaryNoise
	}
	return true
}

func (d qualityReport) validate() (map[string]QualityPeriod, bool) {
	if d.Schema != "research-quality/v1" || !snapshot.DigestPattern.MatchString(d.Dataset) || !snapshot.DigestPattern.MatchString(d.Evidence) || len(d.Periods) < 3 || len(d.Periods) > 28 {
		return nil, false
	}
	periods := map[string]QualityPeriod{}
	var months []string
	for _, p := range d.Periods {
		if _, dup := periods[p.Period]; dup || !p.valid() {
			return nil, false
		}
		periods[p.Period] = p
		if len(p.Period) == 7 {
			months = append(months, p.Period)
		}
	}
	if len(months) < 1 || len(months) > 24 {
		return nil, false
	}
	slices.Sort(months)
	totals := map[string]QualityPeriod{}
	next := ""
	for _, m := range months {
		start, end, e := snapshot.Month(m, zone)
		if e != nil || next != "" && m != next || periods[m].Hours != int(end.Sub(start).Hours()) {
			return nil, false
		}
		next = end.Format("2006-01")
		for _, label := range []string{"all", m[:4]} {
			total := totals[label]
			if !total.add(periods[m], label) {
				return nil, false
			}
			totals[label] = total
		}
	}
	if len(months)+len(totals) != len(periods) {
		return nil, false
	}
	for label, total := range totals {
		if !reflect.DeepEqual(periods[label], total) {
			return nil, false
		}
	}
	return periods, true
}

// Quality checks the entire operator-issued report, including unrequested periods.
// It does not open the underlying archives or expose any source paths.
func Quality(ctx context.Context, root string, q QualityRequest) (QualityResult, error) {
	var zero QualityResult
	if !snapshot.DigestPattern.MatchString(q.ID) || !qualityPeriod.MatchString(q.Period) {
		return zero, invalid("expected quality_sha256 and period all, YYYY or YYYY-MM")
	}
	if e := ctx.Err(); e != nil {
		return zero, e
	}
	dir := filepath.Join(root, "quality")
	if checkDirectory(filepath.Clean(root)) != nil || checkDirectory(dir) != nil {
		return zero, problem("source_not_found", "research quality report unavailable")
	}
	raw, e := readFile(filepath.Join(dir, q.ID+".json"), maxManifest)
	if e != nil {
		return zero, e
	}
	if snapshot.Hash(raw) != q.ID {
		return zero, mismatch()
	}
	var d qualityReport
	// A typed round trip detects omitted zero counts, nulls and misspelled fields.
	var input, expected any
	if !tabular.UniqueJSON(raw) || json.Unmarshal(raw, &d) != nil || json.Unmarshal(raw, &input) != nil {
		return zero, problem("unsupported_format", "invalid research quality document")
	}
	canonical, e := json.Marshal(d)
	if e != nil || json.Unmarshal(canonical, &expected) != nil || !reflect.DeepEqual(input, expected) {
		return zero, problem("unsupported_format", "incomplete research quality document")
	}
	periods, ok := d.validate()
	if !ok {
		return zero, problem("unsupported_format", "inconsistent research quality periods or counts")
	}
	p, ok := periods[q.Period]
	if !ok {
		return zero, problem("outside_coverage", "period outside research quality report")
	}
	return QualityResult{ID: q.ID, QualityIDs: d.QualityIDs, QualityPeriod: p, Caution: "District measurements count cell-hours. CityBikes events in primary gaps do not establish Bicing stock. XEMA daily agreement is retrospective, separate from strict validation. Port observations are unflagged. POWER is model context. Bike-share data by CityBikes contributors and available from https://data.citybik.es."}, nil
}
