package service

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/weather"
)

type Reanalysis struct {
	Model        string              `json:"model"`
	City         string              `json:"city"`
	Point        snapshot.PowerPoint `json:"query_point"`
	SeriesSHA256 string              `json:"series_sha256" jsonschema:"UTC hour and values digest for this window. Equal means the same hourly series, even for different municipal points."`
}

type WeatherCoverage struct {
	Reanalysis   *Reanalysis       `json:"reanalysis,omitempty"`
	Version      string            `json:"version"`
	EvidenceID   string            `json:"evidence_id"`
	Request      Request           `json:"request"`
	Hours        int               `json:"hours"`
	SlotsPerHour int               `json:"slots_per_hour_per_variable"`
	Rule         string            `json:"coverage_rule"`
	Stations     []StationCoverage `json:"stations"`
}
type StationCoverage struct {
	Station            string           `json:"weather_station"`
	Temperature        int              `json:"temperature_hours"`
	Precipitation      int              `json:"precipitation_hours"`
	Complete           int              `json:"complete_hours"`
	Incomplete         int              `json:"incomplete_hours"`
	Wet                int              `json:"positive_precipitation_hours"`
	Dry                int              `json:"zero_precipitation_hours"`
	TemperatureSlots   weather.Coverage `json:"temperature_slots"`
	PrecipitationSlots weather.Coverage `json:"precipitation_slots"`
}

func addSlots(dst *weather.Coverage, c weather.Coverage) {
	dst.Valid += c.Valid
	dst.UsableUnflagged += c.UsableUnflagged
	dst.Absent += c.Absent
	dst.MissingFlag += c.MissingFlag
	dst.RejectedFlag += c.RejectedFlag
	dst.MissingValue += c.MissingValue
	dst.InvalidValue += c.InvalidValue
}

func GetWeatherCoverage(root string, q Request) (WeatherCoverage, error) {
	m, b, err := snapshot.LoadIndex(root, q.SnapshotID)
	if err != nil {
		return WeatherCoverage{}, err
	}
	start, first, last, err := coverageRange(q, m)
	if err != nil {
		return WeatherCoverage{}, err
	}
	r, err := weatherReceipt(m, b, q.SnapshotID, start, first, last)
	if err != nil {
		return WeatherCoverage{}, err
	}
	return *r.WeatherCoverage, nil
}

// Use the same decoded hours as query_spatial. Count the two variables
// independently so incomplete rain cannot become a dry hour.
func weatherReceipt(m snapshot.Manifest, b []byte, id string, start time.Time, first, last int) (Receipt, error) {
	at := func(i int) time.Time { return start.Add(time.Duration(i) * time.Hour) }
	q := Request{SnapshotID: id, Start: at(first).Format(time.RFC3339), End: at(last).Format(time.RFC3339), Timezone: m.Timezone, Grain: "hour"}
	out := WeatherCoverage{Version: "get_weather_coverage/v1", Request: q, Hours: last - first}
	var stations []string
	var read func(string, time.Time) weather.Hour
	switch m.Transform {
	case weather.PowerVersion:
		p, err := weather.DecodePower(m, b)
		if err != nil {
			return Receipt{}, err
		}
		stations = []string{"power:" + m.Profile.City}
		read = func(_ string, t time.Time) weather.Hour { return p.At(t) }
		out.SlotsPerHour = 1
		out.Reanalysis = &Reanalysis{Model: "NASA POWER / MERRA-2", City: m.Profile.City, Point: *m.Profile.Power, SeriesSHA256: p.SeriesDigest(first, last)}
		out.Rule = "One numeric grid estimate per variable per UTC hour. HR labels are interpreted as interval starts. The series ID identifies a municipal query point, not a local station. Neighbouring cities may share the same regional values. No gap filling."
	case weather.PortVersion:
		p, err := weather.DecodePort(m, b)
		if err != nil {
			return Receipt{}, err
		}
		stations = []string{weather.PortStation}
		read = func(_ string, t time.Time) weather.Hour { return p.At(t) }
		out.SlotsPerHour = 6
		out.Rule = "Six numeric ten-minute readings per variable. Port observations have no row-level validation flag. UTC labels are assumed to mark interval ends."
	case weather.Version:
		p, err := weather.Decode(m, b)
		if err != nil {
			return Receipt{}, err
		}
		stations = weather.Stations(m)
		read = p.At
		out.SlotsPerHour = 2
		out.Rule = "Two V-flagged half-hours per variable. Report each requested XEMA source series separately, including entirely absent stations."
	default:
		return Receipt{}, fail("unsupported_edition", "expected hourly Dispensari or XEMA weather")
	}
	if m.Input.Synthetic {
		out.Rule += " Synthetic fixture."
	}
	for _, station := range stations {
		c := StationCoverage{Station: station}
		for i := first; i < last; i++ {
			h := read(station, at(i))
			addSlots(&c.TemperatureSlots, h.TemperatureCoverage)
			addSlots(&c.PrecipitationSlots, h.PrecipitationCoverage)
			if h.TemperatureC != nil {
				c.Temperature++
			}
			if h.PrecipitationMM != nil {
				c.Precipitation++
				if *h.PrecipitationMM > 0 {
					c.Wet++
				} else {
					c.Dry++
				}
				if h.TemperatureC != nil {
					c.Complete++
				}
			}
		}
		c.Incomplete = out.Hours - c.Complete
		out.Stations = append(out.Stations, c)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return Receipt{}, fail("schema_changed", "invalid weather coverage")
	}
	digest := snapshot.Hash(raw)
	out.EvidenceID = fmt.Sprintf("wx1.%s.%d.%d.%s", id, first, last, digest)
	return Receipt{Version: "get_evidence/v1", SnapshotID: id, EvidenceID: out.EvidenceID, Source: m, WeatherCoverage: &out, ResultSHA256: digest}, nil
}

func weatherEvidence(root, id string) (Receipt, error) {
	invalid := fail("evidence_unavailable", "invalid or unknown weather coverage receipt")
	parts := weatherLocator.FindStringSubmatch(id)
	if parts == nil {
		return Receipt{}, invalid
	}
	m, b, err := snapshot.LoadIndex(root, parts[1])
	if err != nil {
		return Receipt{}, err
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return Receipt{}, err
	}
	a, _ := strconv.Atoi(parts[2])
	z, _ := strconv.Atoi(parts[3])
	if a >= z || z > int(end.Sub(start)/time.Hour) {
		return Receipt{}, invalid
	}
	r, err := weatherReceipt(m, b, parts[1], start, a, z)
	if err != nil {
		return Receipt{}, err
	}
	if id != r.EvidenceID {
		return Receipt{}, invalid
	}
	return r, nil
}
