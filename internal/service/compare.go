package service

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

type Period struct {
	Start         string `json:"start" jsonschema:"Inclusive local whole hour with offset"`
	End           string `json:"end" jsonschema:"Exclusive local whole hour with offset"`
	Precipitation string `json:"precipitation,omitempty" jsonschema:"Default any. Wet requires positive hourly mm and dry requires a reported zero."`
}

type CompareRequest struct {
	NoiseID     string  `json:"noise_snapshot_id,omitempty" jsonschema:"Noise imported with -energy. Supply equipment_snapshot_id and noise_monitor_id."`
	EquipmentID string  `json:"equipment_snapshot_id,omitempty"`
	MonitorID   string  `json:"noise_monitor_id,omitempty" jsonschema:"One installation ID for both windows"`
	StatusID    string  `json:"status_snapshot_id,omitempty" jsonschema:"Bicing status. Pair with info_snapshot_id."`
	InfoID      string  `json:"info_snapshot_id,omitempty"`
	WeatherID   string  `json:"weather_snapshot_id,omitempty" jsonschema:"Hourly weather required for wet or dry. Use power:barcelona for regional model estimates. Pair with weather_station."`
	Station     string  `json:"weather_station,omitempty"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	CRS         string  `json:"crs"`
	Radius      float64 `json:"radius_m"`
	Timezone    string  `json:"timezone"`
	Grain       string  `json:"grain"`
	Policy      string  `json:"location_policy,omitempty"`
	First       Period  `json:"first"`
	Second      Period  `json:"second"`
}

type Comparison struct {
	Version    string          `json:"version"`
	Request    CompareRequest  `json:"request"`
	EvidenceID string          `json:"evidence_id"`
	First      PeriodSummary   `json:"first"`
	Second     PeriodSummary   `json:"second"`
	Difference Measures        `json:"difference"`
	Matched    MatchedMeasures `json:"same_weekday_hour"`
	Rules      []string        `json:"rules"`
	Warnings   []string        `json:"warnings"`
}

type interval struct{ start, end time.Time }

func (q *CompareRequest) windows() (SpatialRequest, [2]interval, error) {
	s := SpatialRequest{
		NoiseID: q.NoiseID, EquipmentID: q.EquipmentID, StatusID: q.StatusID, InfoID: q.InfoID,
		WeatherID: q.WeatherID, Station: q.Station, Lat: q.Lat, Lon: q.Lon, CRS: q.CRS, Radius: q.Radius,
		Timezone: q.Timezone, Grain: q.Grain, Policy: q.Policy,
	}
	var spans [2]interval
	if err := s.validate(); err != nil {
		return s, spans, err
	}
	q.Policy = s.Policy
	if (q.NoiseID == "") != (q.MonitorID == "") || len(q.MonitorID) > 64 || strings.TrimSpace(q.MonitorID) != q.MonitorID {
		return s, spans, fail("invalid_request", "supply one noise_monitor_id with the noise and equipment snapshots")
	}
	for i, p := range []*Period{&q.First, &q.Second} {
		switch p.Precipitation {
		case "", "any":
			p.Precipitation = "any"
		case "wet", "dry":
			if q.WeatherID == "" {
				return s, spans, fail("invalid_request", "wet and dry require hourly weather")
			}
		default:
			return s, spans, fail("invalid_request", "expected precipitation any, wet or dry")
		}
		s.Start, s.End = p.Start, p.End
		start, n, _, _, err := s.window()
		if err != nil {
			return s, spans, err
		}
		spans[i] = interval{start, start.Add(time.Duration(n) * time.Hour)}
	}
	a, b := spans[0], spans[1]
	if a.start.Format("2006-01") != b.start.Format("2006-01") {
		return s, spans, fail("outside_coverage", "both windows must use the same snapshot month")
	}
	f, g := q.First.Precipitation, q.Second.Precipitation
	if a.start.Before(b.end) && b.start.Before(a.end) && (f == "any" || g == "any" || f == g) {
		return s, spans, fail("invalid_request", "overlapping windows require opposite wet and dry filters")
	}
	return s, spans, nil
}

func ComparePeriods(root string, q CompareRequest) (Comparison, error) {
	r, err := comparisonReceipt(root, q)
	if err != nil {
		return Comparison{}, err
	}
	return *r.Comparison, nil
}

func comparisonReceipt(root string, q CompareRequest) (Receipt, error) {
	s, spans, err := q.windows()
	if err != nil {
		return Receipt{}, err
	}
	start, end := spans[0].start, spans[0].end
	if spans[1].start.Before(start) {
		start = spans[1].start
	}
	if spans[1].end.After(end) {
		end = spans[1].end
	}
	month := start.Format("2006-01")
	var l layers
	if err = l.load(root, s, month); err != nil {
		return Receipt{}, err
	}
	if l.daily != nil {
		return Receipt{}, fail("unsupported_edition", "daily context cannot classify hourly precipitation")
	}
	if l.noise != nil && !l.energy {
		return Receipt{}, fail("unsupported_edition", "import the noise archive with -energy for complete hourly LAeq")
	}
	if l.equipment != nil && len(l.equipment.Installations[q.MonitorID]) == 0 {
		return Receipt{}, fail("invalid_request", "unknown noise monitor in this equipment snapshot")
	}

	// The same scan serves both groups, including overlapping wet/dry windows.
	s.Start, s.End = start.Format(time.RFC3339), end.Format(time.RFC3339)
	n := int(end.Sub(start) / time.Hour)
	joined := l.describe(s, n, n, "")
	stocks := make([]map[string]int, n)
	if err = l.join(&joined, start, stocks); err != nil {
		return Receipt{}, err
	}
	origin, _, err := snapshot.Month(month, s.Timezone)
	if err != nil {
		return Receipt{}, err
	}
	offset := int(start.Sub(origin) / time.Hour)
	center := bicing.Run{Lat: s.Lat, Lon: s.Lon}
	var groups [2]periodGroup
	for i, row := range joined.Rows {
		at := start.Add(time.Duration(i) * time.Hour)
		h := sample{at: at}
		if row.Bicing != nil && row.Bicing.Bikes != nil {
			h.bikes = row.Bicing.Bikes
			h.stock = stocks[i]
		}
		if l.energy {
			p, located := l.equipment.At(q.MonitorID, at)
			level, complete := l.noise[offset+i].LAeq[q.MonitorID]
			if complete && located && center.Distance(bicing.Run{Lat: p.Lat, Lon: p.Lon}) <= s.Radius {
				h.level = &level
			}
		}
		for k, filter := range []string{q.First.Precipitation, q.Second.Precipitation} {
			if !at.Before(spans[k].start) && at.Before(spans[k].end) {
				groups[k].add(h, filter, row.Weather)
			}
		}
	}
	a, b := groups[0].summary(), groups[1].summary()
	c := Comparison{
		Version: "compare_periods/v1", Request: q, First: a, Second: b,
		Difference: difference(a.Measures, b.Measures), Matched: matchHours(groups[0].hours, groups[1].hours),
		Rules: append(joined.Rules, joined.Distance), Warnings: joined.Warnings,
	}
	c.Rules = append(c.Rules,
		"Differences are first minus second. Metrics use their own usable hours. Null means no usable observations or matches.",
		"Match valid hours by local weekday and clock hour. Average second matches within each first hour, then weight matched first hours equally. Second hours can be reused.")
	if l.status != nil {
		c.Rules = append(c.Rules, "Average hourly totals, bikes per fresh station and the fraction of fresh stations with zero bikes separately. Common-station comparisons use the intersection of fresh station IDs within each pair and skip empty intersections.")
	}
	if l.energy {
		c.Rules = append(c.Rules, "Use only the requested in-radius monitor. Pool complete hours in linear energy for LAeq, including within matches. The median describes individual hourly levels.")
		c.Warnings = append(c.Warnings, "dB inferred from the source column. Calibration is unverified.")
	}
	if l.power != nil {
		c.Rules = append(c.Rules, "For NASA POWER, wet means positive modelled precipitation including trace amounts. Dry means the model reports zero. Unknown hours remain outside both groups.")
	} else if s.WeatherID != "" {
		c.Rules = append(c.Rules, "Wet means precipitation above zero mm and dry means observed zero. Drop unknown precipitation from both filters. Any accepts all hours.")
		c.Warnings = append(c.Warnings, "Station precipitation may differ from local conditions. Nearby hours can belong to the same event.")
	}
	body, err := json.Marshal(c)
	if err != nil {
		return Receipt{}, fail("schema_changed", "invalid comparison result")
	}
	digest := snapshot.Hash(body)
	raw, _ := json.Marshal(q)
	c.EvidenceID = "cmp1." + base64.RawURLEncoding.EncodeToString(raw) + "." + digest
	primary := l.sources[0]
	return Receipt{Version: "get_evidence/v1", EvidenceID: c.EvidenceID, SnapshotID: primary.ID, Source: primary.Source, Additional: l.sources[1:], Comparison: &c, ResultSHA256: digest}, nil
}

func comparisonEvidence(root, id string) (Receipt, error) {
	encoded, digest, ok := strings.Cut(strings.TrimPrefix(id, "cmp1."), ".")
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	invalid := fail("evidence_unavailable", "invalid or unknown comparison receipt")
	var q CompareRequest
	if !ok || !snapshot.DigestPattern.MatchString(digest) || err != nil || json.Unmarshal(raw, &q) != nil {
		return Receipt{}, invalid
	}
	r, err := comparisonReceipt(root, q)
	if err != nil {
		return Receipt{}, err
	}
	if id != r.EvidenceID {
		return Receipt{}, invalid
	}
	return r, nil
}
