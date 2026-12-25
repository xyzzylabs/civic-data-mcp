package places

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func validPoint(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func parsePoint(lat, lon string) (float64, float64) {
	y, e1 := strconv.ParseFloat(strings.TrimSpace(lat), 64)
	x, e2 := strconv.ParseFloat(strings.TrimSpace(lon), 64)
	if e1 != nil || e2 != nil {
		return math.NaN(), math.NaN()
	}
	return y, x
}

func profilePoints(m snapshot.Manifest, b, raw []byte, add func(string, string, float64, float64)) error {
	p := m.Profile
	if p == nil || p.Latitude == "" || p.Longitude == "" {
		return invalid("a point profile must declare latitude and longitude columns")
	}
	lat, lon, label := slices.Index(p.Columns, p.Latitude), slices.Index(p.Columns, p.Longitude), slices.Index(p.Columns, p.Label)
	if lat < 0 || lon < 0 || (p.Label != "" && label < 0) {
		return fail("schema_changed", "invalid point profile columns")
	}
	key := -1
	if len(p.KeyColumns) == 1 {
		key = slices.Index(p.Columns, p.KeyColumns[0])
	}
	n := 0
	_, err := tabular.Visit(m, b, raw, func(row []string) error {
		n++
		name := ""
		if label >= 0 {
			name = row[label]
			if len(name) > 1024 {
				return fail("budget_exceeded", "profile point label exceeds 1024 bytes")
			}
		}
		id := strconv.Itoa(n)
		if key >= 0 {
			id = row[key]
			if len(id) > 256 {
				return fail("budget_exceeded", "profile point key exceeds 256 bytes")
			}
		}
		y, x := parsePoint(row[lat], row[lon])
		add(id, name, y, x)
		return nil
	})
	return err
}
