package tabular

import (
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const packParser = "native-pack-table/v1"

// ValidateProfile is also used when replaying an imported bundle.
func ValidateProfile(file string, p *snapshot.Profile) error {
	bad := fail("invalid_manifest", "invalid pack table schema or field mapping")
	if p == nil || p.City == "" || strings.TrimSpace(p.Title) == "" || len(p.Columns) == 0 || len(p.Columns) > 128 || len(p.KeyColumns) > 8 {
		return bad
	}
	if p.Edition != "" {
		if _, err := time.Parse("2006", p.Edition); err != nil {
			return bad
		}
	}
	if p.Power != nil || len(p.Stations) > 0 {
		return bad
	}
	for key, value := range p.RequiredValues {
		if !slices.Contains(p.Columns, key) || value == "" {
			return bad
		}
	}
	switch filepath.Ext(file) {
	case ".csv":
		if p.Delimiter != "" && p.Delimiter != ";" && p.Delimiter != "," && p.Delimiter != "\t" && p.Delimiter != "|" {
			return bad
		}
	case ".geojson":
		if p.Delimiter != "" || !slices.Contains(p.Columns, "geometry") || p.Latitude == "geometry" || p.Longitude == "geometry" || p.Label == "geometry" || p.Date == "geometry" {
			return bad
		}
	case ".json":
		if p.Delimiter != "" {
			return bad
		}
	default:
		return bad
	}
	for i, c := range p.Columns {
		if strings.TrimSpace(c) == "" || len(c) > 160 || strings.ContainsAny(c, ",\r\n\x00") || slices.Contains(p.Columns[:i], c) {
			return bad
		}
	}
	if (p.Latitude == "") != (p.Longitude == "") || p.Latitude != "" && p.Latitude == p.Longitude {
		return bad
	}
	for _, c := range []string{p.Latitude, p.Longitude, p.Label, p.Date} {
		if c != "" && !slices.Contains(p.Columns, c) {
			return bad
		}
	}
	for i, c := range p.KeyColumns {
		if !slices.Contains(p.Columns, c) || slices.Contains(p.KeyColumns[:i], c) {
			return bad
		}
	}
	for lang, aliases := range p.Aliases {
		if !slices.Contains([]string{"en", "ca", "es", "ru"}, lang) || len(aliases) > 40 {
			return bad
		}
		for _, a := range aliases {
			if strings.TrimSpace(a) == "" || len(a) > 160 {
				return bad
			}
		}
	}
	return nil
}

// PackAdapter only accepts the reviewed mapping supplied by the operator.
func PackAdapter(id, publisher string, p *snapshot.Profile) snapshot.Adapter {
	return snapshot.Adapter{WholeFile: true, Read: read, Describe: func(pin snapshot.Pin, _ time.Time) (snapshot.Manifest, error) {
		if err := ValidateProfile(pin.File, p); err != nil {
			return snapshot.Manifest{}, err
		}
		return snapshot.Manifest{Profile: p, DatasetID: id, Publisher: publisher, DistributionID: pin.File, Input: pin, Member: pin.File, FinalURL: "unknown", Parser: packParser, Transform: Version, Encoding: "UTF-8", IndexSchema: "Declared columns in order, empty cell counts, total records.", Rights: "Check publisher terms before redistribution.", Measurement: "Native cell text. Optional coordinates are WGS84. Date-only fields have no inferred clock."}, nil
	}}
}

func validPackRow(p *snapshot.Profile, month string, row []string) bool {
	value := func(c string) string { return row[slices.Index(p.Columns, c)] }
	for key, want := range p.RequiredValues {
		if value(key) != want {
			return false
		}
	}
	if month != "" && (p.Date == "" || !strings.HasPrefix(value(p.Date), month+"-")) {
		return false
	}
	for _, c := range p.KeyColumns {
		if strings.TrimSpace(value(c)) == "" {
			return false
		}
	}
	if p.Date != "" && value(p.Date) != "" {
		if _, err := time.Parse(time.DateOnly, strings.TrimSuffix(value(p.Date), "T00:00:00.000")); err != nil {
			return false
		}
	}
	if p.Latitude != "" && (value(p.Latitude) != "" || value(p.Longitude) != "") {
		lat, err := strconv.ParseFloat(value(p.Latitude), 64)
		lon, err2 := strconv.ParseFloat(value(p.Longitude), 64)
		return err == nil && err2 == nil && math.Abs(lat) <= 90 && math.Abs(lon) <= 180
	}
	return true
}

// PackJoinable bounds materialization for the hash and R-tree join engine.
// Larger tables still support streaming query_data.
func PackJoinable(m snapshot.Manifest) bool {
	return m.Profile != nil && m.Parser == packParser && m.Transform == Version &&
		m.Counts.Rows > 0 && m.Counts.Rows <= 500000 && len(m.Profile.Columns) <= 4000000/m.Counts.Rows
}
