package indicators

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/directory"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

const schoolsURL = "https://analisi.transparenciacatalunya.cat/d/kvmv-ahh4"

func (e library) load(ctx context.Context, root string) ([]entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	custom, err := tableEntries(root)
	if err != nil {
		return nil, err
	}
	local := map[string][]snapshot.Snapshot{}
	if len(e) > 0 {
		snaps, err := snapshot.List(root)
		if err != nil {
			return nil, err
		}
		for _, s := range snaps {
			file := s.Source.Input.File
			local[file] = append(local[file], s)
		}
	}
	all := []entry{}
	keys := map[string]bool{}
	for _, p := range e {
		for _, src := range p.Sources {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			keys[src.Key] = true
			defs := nativeDefinitions(p, src)
			if len(defs) == 0 {
				for _, m := range packSemantics(p, src) {
					d := Definition{Origin: "pack", SourceKey: src.Key, Dataset: src.DatasetID, Publisher: src.Publisher, City: p.City, Month: src.Month, SourceURL: src.Input.URL, AccessDate: src.AccessDate, InputSHA: src.Input.SHA256,
						Indicator: m.ID, Label: m.Label, SourceField: m.Field, SourceUnit: m.Unit, Unit: m.Unit, Grain: m.Grain, Method: m.Method, Quality: m.Quality, Universe: m.Universe, Role: m.Role, Basis: m.Basis, Descriptive: true}
					if d.Publisher == "" {
						for _, meta := range p.Catalog {
							if meta.ID == src.DatasetID {
								d.Publisher = meta.Publisher
								break
							}
						}
					}
					if src.Profile != nil {
						d.Edition = src.Profile.Edition
					}
					defs = append(defs, d)
				}
			}
			if len(defs) == 0 {
				continue
			}
			for _, s := range directory.Versions(local[src.Input.File], src) {
				if s.Source.Input.SHA256 != src.Input.SHA256 {
					continue
				}
				if src.DatasetID == "pack:"+p.City+":air" {
					observed, err := installedAir(ctx, root, p, src, s)
					if err != nil {
						return nil, err
					}
					defs = append(defs, observed...)
				}
				for i := range defs {
					defs[i].Installed = true
					defs[i].SnapshotID = s.ID
					defs[i].AccessDate = s.Source.AccessDate
				}
				break
			}
			for _, d := range defs {
				all = append(all, entry{Definition: d})
			}
		}
	}
	for _, d := range custom {
		if keys[d.SourceKey] {
			return nil, invalid("indicator source_key conflicts with a pack release")
		}
		all = append(all, d)
	}
	if len(all) > maxEntries {
		return nil, fail("budget_exceeded", "too many indicator definitions")
	}
	slices.SortFunc(all, func(a, b entry) int {
		return cmp.Or(cmp.Compare(a.Indicator, b.Indicator), cmp.Compare(a.SourceKey, b.SourceKey))
	})
	return all, nil
}

func nativeDefinitions(p regions.Pack, s regions.Source) []Definition {
	d := Definition{Origin: "pack", SourceKey: s.Key, Dataset: s.DatasetID, Publisher: s.Publisher, City: p.City, Month: s.Month, SourceURL: s.Input.URL, AccessDate: s.AccessDate, InputSHA: s.Input.SHA256, TerritoryLevel: "municipality"}
	if d.Publisher == "" {
		d.Publisher = catalog.PublisherFor(s.DatasetID)
	}
	profile := s.Profile
	if profile != nil && s.DatasetID == "pack:"+p.City+":schools" && s.Input.Catalogue == schoolsURL && strings.HasPrefix(s.Input.URL, "https://analisi.transparenciacatalunya.cat/resource/kvmv-ahh4.json?") && p.Code != "" && profile.RequiredValues["codi_municipi"] == p.Code && slices.Contains(profile.Columns, "codi_centre") {
		year, err := strconv.Atoi(profile.Edition)
		if err != nil || profile.RequiredValues["curs"] != profile.Edition+"/"+strconv.Itoa(year+1) {
			return nil
		}
		d.Edition = profile.RequiredValues["curs"]
		// A narrower school query cannot stand in for the whole city directory.
		u, err := url.Parse(s.Input.URL)
		if err != nil {
			return nil
		}
		query := u.Query()
		if len(query) != 4 || len(profile.RequiredValues) != 2 || query.Get("$limit") != "10000" || query.Get("$order") != "codi_centre" || query.Get("$where") != "curs='"+d.Edition+"' AND codi_municipi='"+p.Code+"'" || query.Get("$select") != strings.Join(profile.Columns, ",") {
			return nil
		}
		for _, list := range query {
			if len(list) != 1 {
				return nil
			}
		}
		d.Start, d.End = profile.Edition, strconv.Itoa(year+1)
		d.Indicator, d.Label, d.SourceUnit, d.Unit = "school_centres", "Listed school centres", "count", "count"
		d.SourceField = "codi_centre"
		d.Grain, d.Clock, d.Method = "edition", "school year label", "kvmv-ahh4:distinct-centre/v1"
		d.Quality = "Unique nonblank centre codes in the pinned directory, including unlocated rows. No completeness or attendance inference."
		d.Universe = "School directory entries for the municipal code and school year"
		d.Summary = "count"
		return []Definition{d}
	}
	if s.Month == "" {
		return nil
	}
	start, end, err := snapshot.Month(s.Month, p.Timezone)
	if err != nil {
		return nil
	}
	d.Clock = p.Timezone
	d.Start, d.End = start.Format(time.RFC3339), end.Format(time.RFC3339)
	d.Grain = "hour"
	var temp, rain string
	rainUnit := "mm"
	switch {
	case profile != nil && profile.Power != nil:
		d.Method = weather.PowerVersion
		d.Point = profile.Power
		d.Universe = "MERRA-2 grid at one municipal reference point"
		d.Quality = "One UTC interval-start estimate. Adjacent cities can share a grid series. No municipal or station averages."
		temp, rain, rainUnit = "T2M", "PRECTOTCORR", "mm/h"
	case s.DatasetID == catalog.WeatherID || profile != nil && len(profile.Stations) > 0:
		d.Method = weather.Version
		d.Stations = weather.Stations(snapshot.Manifest{Profile: profile})
		d.Universe = "One XEMA station per territory"
		d.Quality = "Two V-flagged half-hours per variable, UTC interval starts. Mean of temperatures or sum of precipitation."
		temp, rain = "codi_variable=32", "codi_variable=35"
	case s.DatasetID == catalog.PortID:
		d.Method = weather.PortVersion
		d.Stations = []string{weather.PortStation}
		d.Universe = "One Dispensari port station"
		d.Quality = "Six unflagged ten-minute values, UTC interval ends assumed. Mean of temperatures or sum of precipitation."
		temp, rain = "TEM_Avg", "PLU_Tot"
	default:
		return nil
	}
	d.Indicator, d.Label, d.SourceUnit, d.Unit, d.SourceField, d.Summary = "temperature_c", "Hourly air temperature", "degC", "degC", temp, "mean"
	r := d
	r.Indicator, r.Label, r.SourceUnit, r.Unit, r.SourceField, r.Summary = "precipitation_mm", "Hourly precipitation depth", rainUnit, "mm", rain, "sum"
	return []Definition{d, r}
}
