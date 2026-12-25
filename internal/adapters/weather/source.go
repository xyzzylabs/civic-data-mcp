// Package weather indexes XEMA observations from a pinned, bounded JSON export.
package weather

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	Version   = "xema-hourly/v1"
	Catalogue = "https://analisi.transparenciacatalunya.cat/d/nzvn-apee"
	endpoint  = "https://analisi.transparenciacatalunya.cat/resource/nzvn-apee.json"
	fields    = "codi_estacio,codi_variable,data_lectura,codi_base,codi_estat,valor_lectura"
)

func ValidStation(s string) bool { return s == "D5" || s == "X4" || s == "X8" }

// URL describes the permitted export. The adapter never fetches it.
// A month contains at most 745 elapsed hours, so all six half-hour
// series fit on one page (8,940 possible records).
func URL(start, end time.Time) string {
	return stationURL(start, end, []string{"D5", "X4", "X8"})
}

func stationURL(start, end time.Time, stations []string) string {
	return endpoint + "?" + url.Values{
		"$select": {fields},
		"$where":  {"codi_estacio in ('" + strings.Join(stations, "','") + "') AND codi_variable in ('32','35') AND data_lectura >= '" + start.UTC().Format("2006-01-02T15:04:05") + "' AND data_lectura < '" + end.UTC().Format("2006-01-02T15:04:05") + "'"},
		"$order":  {"data_lectura,codi_estacio,codi_variable"},
		"$limit":  {"10000"},
	}.Encode()
}

var Adapter = snapshot.Adapter{Zone: "Europe/Madrid", Describe: describe, Read: read}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

const ArchiveFile = "weather.json"

func archiveURL(start time.Time) string {
	u, _ := url.Parse(URL(start, start.AddDate(0, 1, 0)))
	q := u.Query()
	q.Set("$select", "codi_estacio,codi_variable,data_lectura,valor_lectura,codi_estat,codi_base")
	q.Set("$limit", "15000")
	u.RawQuery = q.Encode()
	return u.String()
}

func describe(pin snapshot.Pin, start time.Time) (snapshot.Manifest, error) {
	var m snapshot.Manifest
	archived := pin.File == ArchiveFile
	if !archived && pin.File != "xema-"+start.Format("2006-01")+".json" {
		return m, fail("unsupported_edition", "expected xema-YYYY-MM.json for the requested month")
	}
	m = monthlyManifest(pin)
	if archived {
		m.Parser = "xema-archive-json/v1"
		m.Columns = "codi_estacio,codi_variable,data_lectura,valor_lectura,codi_estat,codi_base"
		m.DistributionID = "xema-archive-" + start.Format("2006-01")
	}
	if pin.Synthetic {
		m.Publisher = "Synthetic fixture"
		m.DatasetID = "synthetic-xema"
		m.DistributionID = "synthetic"
		m.FinalURL = "not applicable"
		m.Rights = "Generated test inputs only."
		pin.URL, pin.Catalogue = "", ""
	} else {
		want := URL(start, start.AddDate(0, 1, 0))
		if archived {
			want = archiveURL(start)
		}
		u, err := url.Parse(pin.URL)
		if err != nil {
			return m, fail("invalid_manifest", "invalid XEMA URL")
		}
		q, err := url.ParseQuery(u.RawQuery)
		u.RawQuery = q.Encode()
		if err != nil || u.String() != want || (pin.Catalogue != "" && pin.Catalogue != Catalogue) {
			return m, fail("unsupported_edition", "expected the specified XEMA export for this Barcelona month")
		}
		pin.URL = want
	}
	m.Input = pin
	return m, nil
}

var stationCode = regexp.MustCompile("^[A-Z0-9]{2}$")

// CityAdapter binds the existing XEMA reader to a reviewed municipal station
// list. Its results cannot be used as Barcelona weather context.
func CityAdapter(id string, profile *snapshot.Profile) snapshot.Adapter {
	a := Adapter
	a.Describe = func(pin snapshot.Pin, start time.Time) (snapshot.Manifest, error) {
		if profile.Power != nil || len(profile.Stations) < 1 || len(profile.Stations) > 3 || !slices.IsSorted(profile.Stations) || pin.Synthetic || pin.Catalogue != Catalogue || profile.City == "" || strings.TrimSpace(profile.Title) == "" || len(profile.Columns) != 0 || profile.Date != "" || profile.Edition != "" || profile.Latitude != "" || profile.Longitude != "" || profile.Label != "" || len(profile.KeyColumns) != 0 || len(profile.RequiredValues) != 0 || profile.Delimiter != "" {
			return snapshot.Manifest{}, fail("invalid_manifest", "invalid XEMA city profile")
		}
		for i, s := range profile.Stations {
			if !stationCode.MatchString(s) || i > 0 && s == profile.Stations[i-1] {
				return snapshot.Manifest{}, fail("invalid_manifest", "invalid or duplicate station code")
			}
		}
		if pin.URL != stationURL(start, start.AddDate(0, 1, 0), profile.Stations) || pin.File != profile.City+"-xema-"+start.Format("2006-01")+".json" {
			return snapshot.Manifest{}, fail("invalid_manifest", "expected a monthly XEMA query restricted to the listed stations")
		}
		m := monthlyManifest(pin)
		m.DatasetID = id
		m.Profile = profile
		m.Parser = "xema-city-json/v1"
		m.Input = pin
		return m, nil
	}
	return a
}

// Stations includes series that were requested but never reported.
func Stations(m snapshot.Manifest) []string {
	if m.Profile != nil {
		return slices.Clone(m.Profile.Stations)
	}
	return []string{"D5", "X4", "X8"}
}

func stationAllowed(m *snapshot.Manifest, id string) bool {
	if m.Profile != nil {
		return slices.Contains(m.Profile.Stations, id)
	}
	return ValidStation(id)
}

func monthlyManifest(pin snapshot.Pin) snapshot.Manifest {
	return snapshot.Manifest{
		Publisher: "Servei Meteorològic de Catalunya",
		DatasetID: catalog.WeatherID, DistributionID: pin.File, Member: pin.File,
		FinalURL: "unknown", Rights: "Redistribution terms unverified. Local analysis only.",
		Encoding: "UTF-8", Columns: fields, Parser: "xema-json/v2", Transform: Version,
		Excluded:    &snapshot.Excluded{},
		Measurement: "XEMA 32 air temperature (°C, mean) and 35 precipitation (mm, total). UTC interval starts, SH base, V flag only.",
		IndexSchema: "Pairs of half-hour slots per elapsed hour, station and variable, with quality states and values in tenths",
	}
}
