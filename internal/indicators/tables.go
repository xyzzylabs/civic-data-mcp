package indicators

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

// Operator mappings are declarative and reference content-addressed tables.
// Only the fixed, bounded sidecar in the selected store may define them.
type mapping struct {
	SourceKey      string   `json:"source_key"`
	TableID        string   `json:"table_id"`
	Publisher      string   `json:"publisher"`
	Indicator      string   `json:"indicator"`
	Label          string   `json:"label"`
	TerritoryField string   `json:"territory_field"`
	TerritoryLevel string   `json:"territory_level"`
	PeriodField    string   `json:"period_field"`
	ValueField     string   `json:"value_field"`
	Method         string   `json:"method"`
	Universe       string   `json:"universe"`
	Quality        string   `json:"quality"`
	Grain          string   `json:"grain"`
	Clock          string   `json:"clock"`
	Start          string   `json:"start"`
	End            string   `json:"end_exclusive"`
	Summary        string   `json:"summary"`
	Unit           string   `json:"unit"`
	Missing        []string `json:"missing_values,omitempty"`
}
type catalogFile struct {
	Version  string    `json:"version"`
	Mappings []mapping `json:"mappings"`
}

var keyPattern = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{0,95}$")
var numeric = regexp.MustCompile("^[+-]?[0-9]+([.][0-9]+)?$")

func clean(s string) bool {
	return s != "" && len(s) <= 160 && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func tableEntries(root string) ([]entry, error) {
	path := filepath.Join(root, "indicator-catalog.json")
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	const cap = 256 << 10
	bad := fail("invalid_catalog", "expected a bounded civic-indicators/v1 file of unique, complete table mappings")
	if err != nil || !st.Mode().IsRegular() || st.Size() > cap {
		return nil, bad
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, bad
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return nil, bad
	}
	raw, err := io.ReadAll(io.LimitReader(f, cap+1))
	if err != nil || int64(len(raw)) != st.Size() || !jsoncheck.UniqueJSON(raw) {
		return nil, bad
	}
	var c catalogFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&c) != nil || c.Version != "civic-indicators/v1" || len(c.Mappings) == 0 || len(c.Mappings) > 128 {
		return nil, bad
	}
	var rows []entry
	keys := map[[2]string]bool{}
	sources := map[string]string{}
	digest := snapshot.Hash(raw)
	for i := range c.Mappings {
		m := &c.Mappings[i]
		pair := [2]string{m.SourceKey, m.Indicator}
		if keys[pair] || !keyPattern.MatchString(m.SourceKey) || !keyPattern.MatchString(m.Indicator) || !snapshot.DigestPattern.MatchString(m.TableID) {
			return nil, bad
		}
		if prev := sources[m.SourceKey]; prev != "" && prev != m.TableID {
			return nil, bad
		}
		sources[m.SourceKey] = m.TableID
		keys[pair] = true
		for _, s := range []string{m.Label, m.Publisher, m.TerritoryField, m.TerritoryLevel, m.PeriodField, m.ValueField, m.Method, m.Universe, m.Quality, m.Clock} {
			if !clean(s) {
				return nil, bad
			}
		}
		for _, field := range []string{m.Publisher, m.Method, m.Universe, m.TerritoryLevel, m.Quality, m.Clock} {
			switch strings.ToLower(field) {
			case "unknown", "unspecified", "n/a", "unverified", "?":
				return nil, bad
			}
		}
		if m.PeriodField == m.ValueField || m.TerritoryField == m.PeriodField || m.TerritoryField == m.ValueField || len(m.Missing) > 16 {
			return nil, bad
		}
		for _, s := range m.Missing {
			if len(s) > 160 {
				return nil, bad
			}
		}
		u, ok := lookupUnit(m.Unit)
		if !ok || !u.allows(m.Summary) {
			return nil, bad
		}
		if _, err := m.labels(); err != nil {
			return nil, bad
		}
		p, err := tables.ReadPin(root, m.TableID)
		if err != nil {
			return nil, err
		}
		if !p.Streamable() {
			return nil, bad
		}
		d := Definition{Indicator: m.Indicator, Label: m.Label, SourceKey: m.SourceKey, Dataset: p.DatasetID, Publisher: m.Publisher,
			SourceURL: p.URL, AccessDate: p.AccessDate, InputSHA: p.SHA256, TableID: m.TableID, MappingSHA: digest, Origin: "operator", Installed: true,
			TerritoryField: m.TerritoryField, TerritoryLevel: m.TerritoryLevel, PeriodField: m.PeriodField, SourceField: m.ValueField, SourceUnit: m.Unit, Unit: u.unit,
			Method: m.Method, Universe: m.Universe, Quality: m.Quality, Grain: m.Grain, Clock: m.Clock, Start: m.Start, End: m.End, Summary: m.Summary}
		rows = append(rows, entry{Definition: d, mapping: m})
	}
	return rows, nil
}
func (m mapping) labels() ([]string, error) {
	format := map[string]string{"day": time.DateOnly, "month": "2006-01", "year": "2006"}[m.Grain]
	a, e1 := time.Parse(format, m.Start)
	b, e2 := time.Parse(format, m.End)
	if format == "" || e1 != nil || e2 != nil || !a.Before(b) {
		return nil, invalid("expected a nonempty calendar interval")
	}
	var labels []string
	for t := a; t.Before(b); {
		if len(labels) >= maxPeriods {
			return nil, fail("budget_exceeded", "too many periods")
		}
		labels = append(labels, t.Format(format))
		switch m.Grain {
		case "day":
			t = t.AddDate(0, 0, 1)
		case "month":
			t = t.AddDate(0, 1, 0)
		case "year":
			t = t.AddDate(1, 0, 0)
		}
	}
	return labels, nil
}
func readTable(ctx context.Context, root string, m mapping, territory string, areas *territoryIndex) (series, error) {
	labels, err := m.labels()
	if err != nil {
		return series{}, err
	}
	v := series{labels: labels, values: map[string]float64{}}
	index := map[string]bool{}
	for _, s := range labels {
		index[s] = true
	}
	var parsed bool
	var loc, per, val int
	areaCodes := map[string]string{}
	_, err = tables.Scan(ctx, root, m.TableID, nil, func(fields, row []string) error {
		if !parsed {
			loc, per, val = slices.Index(fields, m.TerritoryField), slices.Index(fields, m.PeriodField), slices.Index(fields, m.ValueField)
			if loc < 0 || per < 0 || val < 0 {
				return invalid("expected mapped visible columns")
			}
			parsed = true
		}
		area := row[loc]
		if areas != nil {
			var err error
			area, err = mappedArea(areas, areaCodes, m.TerritoryLevel, area)
			if err != nil {
				return err
			}
			if len(areaCodes) > maxMappingCells {
				return fail("budget_exceeded", "too many territories")
			}
		}
		if area != territory {
			return nil
		}
		key := row[per]
		available, valid := index[key]
		if !valid || !available {
			return invalid("period outside declared range or duplicate territory-period row")
		}
		index[key] = false
		x, err := mappedDecimal(&m, row[val])
		if err != nil || x == nil {
			return err
		}
		v.values[strings.Clone(key)], _ = x.Float64()
		return nil
	})
	if err == nil && !parsed {
		return series{}, invalid("no table rows to validate")
	}
	return v, err
}
