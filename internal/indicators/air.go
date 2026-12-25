package indicators

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const airMethod = "tasf-thgu:station-slot/v1"

// The magnitude and published name must agree. These pairs concern the
// XVPCA station CSV only. Municipal codes can have different meanings.
type pollutant struct{ label, id string }

var airCodes = map[string]pollutant{
	"1": {"SO2", "so2"}, "6": {"CO", "co"}, "7": {"NO", "no"}, "8": {"NO2", "no2"},
	"9": {"PM2.5", "pm25"}, "10": {"PM10", "pm10"}, "11": {"PM1", "pm1"},
	"12": {"NOX", "nox"}, "14": {"O3", "o3"}, "65": {"H2S", "h2s"},
}

var airMunicipality = regexp.MustCompile("^[0-9]{5}$")
var airStation = regexp.MustCompile("^[0-9]{8}$")
var airFields = func() []string {
	fields := strings.Split("codi_ine,municipi,codi_eoi,nom_estacio,data,magnitud,contaminant,unitats,latitud,longitud", ",")
	for i := 1; i <= 24; i++ {
		fields = append(fields, fmt.Sprintf("h%02d", i))
	}
	return fields
}()

// Restrict numeric comparisons to the reviewed monthly municipal query.
// Unrecognized profiles can still provide the usual descriptive metadata.
func airQuery(city, code string, src regions.Source) bool {
	p := src.Profile
	if p == nil || p.City != city || src.DatasetID != "pack:"+city+":air" || src.Input.Synthetic ||
		!strings.HasSuffix(src.Input.File, ".csv") || src.Input.Catalogue != "https://analisi.transparenciacatalunya.cat/d/tasf-thgu" ||
		!airMunicipality.MatchString(code) || len(p.RequiredValues) != 1 || p.RequiredValues["codi_ine"] != code ||
		p.Edition != "" || p.Delimiter != "" && p.Delimiter != "," || p.Date != "data" ||
		!slices.Equal(p.Columns, airFields) || !slices.Equal(p.KeyColumns, []string{"codi_eoi", "data", "magnitud"}) {
		return false
	}
	u, err := url.Parse(src.Input.URL)
	if err != nil || u.Scheme != "https" || u.Host != "analisi.transparenciacatalunya.cat" || u.EscapedPath() != "/resource/tasf-thgu.csv" || u.User != nil || u.Fragment != "" {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q) != 4 {
		return false
	}
	for _, values := range q {
		if len(values) != 1 {
			return false
		}
	}
	start, err := time.Parse("2006-01", src.Month)
	if err != nil {
		return false
	}
	where := "codi_ine='" + code + "' AND data >= '" + start.Format(time.DateOnly) + "' AND data < '" + start.AddDate(0, 1, 0).Format(time.DateOnly) + "'"
	return q.Get("$select") == strings.Join(airFields, ",") && q.Get("$where") == where && q.Get("$order") == "codi_eoi,data,magnitud" && q.Get("$limit") == "5000"
}

func installedAir(ctx context.Context, root string, p regions.Pack, src regions.Source, snap snapshot.Snapshot) ([]Definition, error) {
	if !airQuery(p.City, p.Code, src) {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m := snap.Source
	if m.Input != src.Input || m.Publisher != src.Publisher || m.DatasetID != src.DatasetID || m.DeclaredMonth != src.Month || !reflect.DeepEqual(m.Profile, src.Profile) {
		return nil, invalid("air release does not match the selected pack")
	}
	defs, _, err := scanAir(ctx, root, snap.ID, src.Key, src.Input.SHA256, "", "")
	return defs, err
}

func airSeries(ctx context.Context, root string, d entry, t Territory) (series, error) {
	if !slices.Contains(d.Stations, t.Station) || d.Method != airMethod {
		return series{}, invalid("select a listed air station")
	}
	defs, result, err := scanAir(ctx, root, d.SnapshotID, d.SourceKey, d.InputSHA, d.Indicator, t.Station)
	if err != nil {
		return series{}, err
	}
	if !slices.ContainsFunc(defs, func(v Definition) bool { return reflect.DeepEqual(v, d.Definition) }) {
		return series{}, invalid("air definition mismatch")
	}
	return result, nil
}

// Discovery and observation reads verify the same original bytes. Only
// the requested pollutant at the selected station is materialized.
func scanAir(ctx context.Context, root, id, key, digest, indicator, station string) ([]Definition, series, error) {
	var out series
	if err := ctx.Err(); err != nil {
		return nil, out, err
	}
	// Inspect the content-addressed manifest and backing file sizes before
	// allocating buffers. This fixed projection fits far below generic limits.
	snap, err := snapshot.Inspect(root, id)
	if err != nil {
		return nil, out, err
	}
	m := snap.Source
	if m.Bytes > 4<<20 {
		return nil, out, fail("budget_exceeded", "air CSV exceeds 4 MiB")
	}
	if m.Profile == nil || m.Input.SHA256 != digest || !tabular.PackJoinable(m) || m.Counts.Rows >= 5000 ||
		!airQuery(m.Profile.City, m.Profile.RequiredValues["codi_ine"], regions.Source{DatasetID: m.DatasetID, Input: m.Input, Month: m.DeclaredMonth, Profile: m.Profile}) {
		return nil, out, invalid("expected a complete monthly XVPCA station selection below the row limit")
	}
	_, indexName := snapshot.Filenames(m)
	budget := int64(64 << 10)
	if err := charge(filepath.Join(root, id, indexName), &budget); err != nil {
		return nil, out, err
	}
	_, index, raw, err := snapshot.LoadSource(root, id)
	if err != nil {
		return nil, out, err
	}
	start, _ := time.Parse("2006-01", m.DeclaredMonth)
	end := start.AddDate(0, 1, 0)
	if station != "" {
		out.values = map[string]float64{}
		for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
			for _, slot := range airFields[10:] {
				out.labels = append(out.labels, day.Format(time.DateOnly)+"/"+slot)
			}
		}
	}
	seen := map[[3]string]bool{}
	stations := map[string]map[string]bool{}
	sourceUnits := map[string]string{}
	meta, err := tabular.Visit(m, index, raw, func(row []string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(row) != len(airFields) {
			return invalid("invalid XVPCA row width")
		}
		eoi, date, code, name, unit := row[2], strings.TrimSuffix(row[4], "T00:00:00.000"), row[5], row[6], row[7]
		day, parseErr := time.Parse(time.DateOnly, date)
		if parseErr != nil || day.Before(start) || !day.Before(end) || row[0] != m.Profile.RequiredValues["codi_ine"] {
			return invalid("XVPCA row outside municipality or calendar window")
		}
		k := [3]string{eoi, date, code}
		if !airStation.MatchString(eoi) || !strings.HasPrefix(eoi, row[0]) || seen[k] {
			return invalid("invalid station or duplicate XVPCA station-day-pollutant key")
		}
		seen[k] = true
		p, ok := airCodes[code]
		if !ok || p.label != name {
			return invalid("unrecognized XVPCA pollutant code and name")
		}
		u, ok := lookupUnit(unit)
		if !ok || u.unit != "ug/m3" || !strings.HasSuffix(unitKey(unit), "/m3") || sourceUnits[code] != "" && sourceUnits[code] != unit {
			return invalid("expected one explicit mass per cubic metre unit for each XVPCA pollutant")
		}
		sourceUnits[code] = unit
		hasData := false
		for i, rawValue := range row[10:] {
			if rawValue == "" {
				continue
			}
			if len(rawValue) > 40 || !numeric.MatchString(rawValue) || strings.HasPrefix(rawValue, "-") {
				return invalid("invalid XVPCA concentration")
			}
			hasData = true
			if station == eoi && indicator == p.id {
				x, err := mappedDecimal(&mapping{Unit: unit}, rawValue)
				if err != nil || x == nil {
					return invalid("invalid XVPCA measurement")
				}
				out.values[date+"/"+airFields[10+i]], _ = x.Float64()
			}
		}
		if hasData {
			if stations[code] == nil {
				stations[code] = map[string]bool{}
			}
			stations[code][eoi] = true
		}
		return nil
	})
	if err != nil {
		return nil, series{}, err
	}
	if meta.Rows != len(seen) || meta.Rows >= 5000 {
		return nil, series{}, invalid("possibly truncated XVPCA release")
	}
	var defs []Definition
	for _, code := range slices.Sorted(maps.Keys(stations)) {
		p := airCodes[code]
		defs = append(defs, Definition{
			Origin: "pack", SourceKey: key, Dataset: m.DatasetID, Publisher: m.Publisher, City: m.Profile.City, Month: m.DeclaredMonth,
			SourceURL: m.Input.URL, AccessDate: m.AccessDate, InputSHA: m.Input.SHA256, SnapshotID: id, Installed: true,
			Role: "measurement", Basis: "adapter", Indicator: p.id, Label: p.label + " concentration", SourceField: "magnitud=" + code + ", contaminant=" + p.label + ", h01–h24",
			SourceUnit: sourceUnits[code], Unit: "ug/m3", Summary: "mean", Method: airMethod, TerritoryLevel: "municipality", TerritoryField: "codi_ine", PeriodField: "data",
			Stations: slices.Sorted(maps.Keys(stations[code])), Start: start.Format(time.DateOnly) + "/h01", End: end.Format(time.DateOnly) + "/h01",
			Grain: "source_slot", Clock: "XVPCA source slots h01–h24 (timezone unverified)", Universe: "One reporting XVPCA station per municipality",
			Quality: "Mean over shared nonempty date and slot labels. Source validity and interval boundaries unverified. No citywide estimate.",
		})
	}
	return defs, out, nil
}
