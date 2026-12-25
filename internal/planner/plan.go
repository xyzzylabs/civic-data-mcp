// Package planner resolves local requests into bounded queries over installed data.
package planner

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/places"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/hourly"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	fusion "github.com/xyzzylabs/civic-data-mcp/internal/layers"
	"github.com/xyzzylabs/civic-data-mcp/internal/native"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const planZone = "Europe/Madrid"

type PlanRequest struct {
	Date        string   `json:"date,omitempty" jsonschema:"One MITMS departure date YYYY-MM-DD, without timezone conversion."`
	Question    string   `json:"question,omitempty" jsonschema:"Local data question. Supply this or datasets."`
	City        string   `json:"city,omitempty" jsonschema:"Installed city name or pack slug, e.g. Girona or mataro. Disambiguates shared source aliases."`
	Language    string   `json:"language,omitempty" jsonschema:"en, es, ca or ru. Omit for multilingual matching."`
	Month       string   `json:"month,omitempty" jsonschema:"Whole YYYY-MM calendar month in Europe/Madrid"`
	Year        string   `json:"year,omitempty" jsonschema:"Whole YYYY year or year identifying a pack edition. Mutually exclusive with month."`
	Place       string   `json:"place,omitempty" jsonschema:"Local place to resolve. Add radius_m for points."`
	Lat         float64  `json:"lat,omitempty"`
	Lon         float64  `json:"lon,omitempty"`
	Radius      float64  `json:"radius_m,omitempty"`
	PairRadius  float64  `json:"pair_radius_m,omitempty" jsonschema:"Maximum distance in metres between municipal point layers, 1 to 10000"`
	District    string   `json:"district,omitempty"`
	Datasets    []string `json:"datasets,omitempty" jsonschema:"Explicit IDs or exact catalogue aliases override question topics."`
	SnapshotIDs []string `json:"snapshot_ids,omitempty" jsonschema:"Pin one edition per selected dataset or dependency to resolve ambiguity."`
	Grain       string   `json:"grain,omitempty" jsonschema:"hour, day, month, year or snapshot. Municipal air joins default to day."`
	Clock       string   `json:"road_clock,omitempty" jsonschema:"Pass Europe/Madrid to interpret local unzoned road timestamps."`
	Context     bool     `json:"include_context,omitempty" jsonschema:"Allow time-only observations outside an area filter."`
	Station     string   `json:"weather_station,omitempty" jsonschema:"Station code from the selected XEMA month or D5, X4 or X8 for Barcelona weather."`
}

type PlanIssue struct {
	Code    string   `json:"code"`
	Field   string   `json:"field"`
	Message string   `json:"message"`
	Choices []string `json:"choices,omitempty"`
}

type PlanSource struct {
	URL         string   `json:"source_url,omitempty"`
	AccessDate  string   `json:"access_date,omitempty"`
	InputSHA256 string   `json:"input_sha256,omitempty"`
	DatasetID   string   `json:"dataset_id"`
	SnapshotID  string   `json:"snapshot_id,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Grain       string   `json:"source_grain,omitempty"`
	Reason      string   `json:"reason"`
	Synthetic   bool     `json:"synthetic"`
	City        string   `json:"city,omitempty"`
	Edition     string   `json:"edition_year,omitempty"`
	Points      bool     `json:"point_geometry,omitempty"`
	DateColumn  string   `json:"date_column,omitempty"`
	Stations    []string `json:"weather_stations,omitempty"`
}

func (src *PlanSource) cite(m snapshot.Manifest) {
	src.Synthetic = m.Input.Synthetic
	if !src.Synthetic {
		src.URL, src.AccessDate, src.InputSHA256 = m.Input.URL, m.AccessDate, m.Input.SHA256
	}
}

type PlanResult struct {
	PlanID            string              `json:"plan_id,omitempty" jsonschema:"Digest of a ready plan and its normalized request. Pass this and the original request to execute_plan."`
	MobilityArguments map[string]any      `json:"mobility_arguments,omitempty" jsonschema:"Executable arguments for the chosen native mobility reader."`
	Version           string              `json:"version"`
	Status            string              `json:"status" jsonschema:"ready or blocked. Planning does not measure source coverage."`
	Tool              string              `json:"tool,omitempty"`
	Arguments         *fusion.Request     `json:"arguments,omitempty" jsonschema:"Executable join_sources arguments when ready."`
	DataArguments     *native.DataRequest `json:"data_arguments,omitempty" jsonschema:"Executable query_data arguments for a single local table."`
	MapArguments      *places.MapRequest  `json:"map_arguments,omitempty" jsonschema:"Executable get_geojson arguments for a point table."`
	WeatherArguments  *hourly.Request     `json:"weather_arguments,omitempty" jsonschema:"Executable get_weather_coverage arguments for monthly XEMA station or NASA POWER model data."`
	Place             *places.Result      `json:"place,omitempty"`
	Sources           []PlanSource        `json:"sources,omitempty"`
	Assumptions       []string            `json:"assumptions,omitempty"`
	Issues            []PlanIssue         `json:"issues,omitempty"`
}

func (p *PlanResult) block(code, field, message string, choices ...string) {
	p.Issues = append(p.Issues, PlanIssue{code, field, message, choices})
}

func (p *PlanResult) note(s string) {
	if !slices.Contains(p.Assumptions, s) {
		p.Assumptions = append(p.Assumptions, s)
	}
}

// Plain-language matching is deliberately bounded. Only whole tokens can
// select a dataset. Prefer the longest phrase, then ask about ties.
type planLexicon map[string][]string

func (l planLexicon) add(id string, aliases ...string) {
	for _, a := range aliases {
		key := catalog.Normalize(a)
		if key != "" && !slices.Contains(l[key], id) {
			l[key] = append(l[key], id)
		}
	}
}

func planningLexicon(language, city string, local []snapshot.Snapshot) planLexicon {
	l := planLexicon{}
	for _, lang := range []string{"en", "es", "ca", "ru"} {
		if (city != "" && city != "barcelona") || (language != "" && language != lang) {
			continue
		}
		for id, terms := range catalog.PlanningAliases(lang) {
			l.add(id, terms...)
		}

	}
	for _, s := range local {
		m := s.Source
		if m.Profile == nil {
			if city == "" || city == "barcelona" {
				l.add(m.DatasetID, m.DatasetID)
			}
			continue
		}
		if city != "" && city != m.Profile.City {
			continue
		}
		l.add(m.DatasetID, m.DatasetID, m.Profile.Title)
		l.add(m.DatasetID, catalog.ProfileTerms(m.DatasetID, m.Profile, language)...)
	}
	for _, ids := range l {
		slices.Sort(ids)
	}
	return l
}

func (l planLexicon) match(words []string) (string, int) {
	for end := len(words); end > 0; end-- {
		key := strings.Join(words[:end], " ")
		if len(l[key]) != 0 {
			return key, end
		}
	}
	return "", 0
}

// Match only complete city names. The executable always uses the canonical
// slug from a local profile. Keep the original question tokens intact so
// dataset IDs and names that contain a city can still match as a whole.
func cityLength(words []string, city string) int {
	if city == "" {
		return 0
	}
	for n := min(len(words), strings.Count(city, "-")+1); n > 0; n-- {
		if catalog.CitySlug(strings.Join(words[:n], " ")) == city {
			return n
		}
	}
	return 0
}

func (p *PlanResult) identifyCity(q *PlanRequest, words []string, local []snapshot.Snapshot, pins map[string]string) {
	cities := []string{"barcelona"}
	bind := func(city string) {
		if q.City != "" && q.City != city {
			p.block("conflicting_city", "city", "Choose one city and its own datasets and snapshots.", q.City, city)
			return
		}
		q.City = city
	}
	if q.City != "" {
		q.City = catalog.CitySlug(q.City)
		if q.City == "" {
			p.block("unknown_city", "city", "Use a city name or pack slug.")
			return
		}
	}
	for _, s := range local {
		m := s.Source
		city := "barcelona"
		if m.Profile != nil {
			city = m.Profile.City
		}
		if !slices.Contains(cities, city) {
			cities = append(cities, city)
		}
		if pins[m.DatasetID] != "" || slices.Contains(q.Datasets, m.DatasetID) {
			bind(city)
			if len(p.Issues) > 0 {
				return
			}
		}
	}
	// Prefer the full municipality name over a shorter matching prefix.
	slices.SortFunc(cities, func(a, b string) int { return len(b) - len(a) })
	for i := 0; i < len(words); i++ {
		for _, city := range cities {
			if n := cityLength(words[i:], city); n > 0 {
				bind(city)
				if len(p.Issues) > 0 {
					return
				}
				i += n - 1
				break
			}
		}
	}
	if q.City != "" && !slices.Contains(cities, q.City) {
		slices.Sort(cities)
		p.block("unknown_city", "city", "Install a source for the requested city or choose an available city.", cities...)
	}
}

var monthWords = []string{
	"january enero gener январь январе января",
	"february febrero febrer февраль феврале февраля",
	"march marzo marc март марте марта",
	"april abril апрель апреле апреля",
	"may mayo maig май мае мая",
	"june junio juny июнь июне июня",
	"july julio juliol июль июле июля",
	"august agosto agost август августе августа",
	"september septiembre setembre сентябрь сентябре сентября",
	"october octubre октябрь октябре октября",
	"november noviembre novembre ноябрь ноябре ноября",
	"december diciembre desembre декабрь декабре декабря",
}

var isoMonth = regexp.MustCompile(`\b20[0-9]{2}-[0-9]{2}\b`)
var yearText = regexp.MustCompile(`^20[0-9]{2}$`)

func (p *PlanResult) calendar(q *PlanRequest) []string {
	question := strings.ToLower(q.Question)
	months := isoMonth.FindAllString(question, -1)
	words := strings.Fields(catalog.Normalize(isoMonth.ReplaceAllString(question, " ")))
	rest := make([]string, 0, len(words))
	for i := 0; i < len(words); i++ {
		w := words[i]
		month := slices.IndexFunc(monthWords, func(names string) bool { return slices.Contains(strings.Fields(names), w) })
		j := i + 1
		if j < len(words) && (words[j] == "de" || words[j] == "del") {
			j++
		}
		if month >= 0 && j < len(words) && yearText.MatchString(words[j]) {
			months = append(months, fmt.Sprintf("%s-%02d", words[j], month+1))
			i = j
		} else if yearText.MatchString(w) {
			if q.Year != "" && q.Year != w {
				p.block("multiple_years", "year", "Choose a single calendar year.")
			}
			q.Year = w
		} else {
			rest = append(rest, w)
		}
	}
	if len(months) > 1 {
		p.block("multiple_months", "month", "Choose one month per plan. Use compare_periods for two windows within one month.")
	} else if len(months) == 1 {
		if q.Month != "" && q.Month != months[0] {
			p.block("conflicting_month", "month", "Reconcile the question and month.")
		}
		q.Month = months[0]
	}
	if q.Month != "" {
		if _, _, err := snapshot.Month(q.Month, planZone); err != nil {
			p.block("invalid_month", "month", "Use YYYY-MM from 2000 to 2099.")
		}
	}
	if q.Year != "" && (!yearText.MatchString(q.Year) || q.Month != "") {
		p.block("invalid_year", "year", "Choose a year from 2000 to 2099 or a single month.")
	}
	return rest
}

// Guard unsupported intent before falling back to a monthly observation
// plan. In particular, never turn a period contrast into a single series.
func (p *PlanResult) topics(q *PlanRequest, words []string, l planLexicon, pins map[string]string) []string {
	var ids []string
	choose := func(term string) {
		matches := l[term]
		if len(matches) > 1 {
			var pinned []string
			for _, id := range matches {
				if pins[id] != "" {
					pinned = append(pinned, id)
				}
			}
			if len(pinned) == 1 {
				matches = pinned
			}
		}
		if len(matches) == 2 && slices.Contains(matches, catalog.BicingStatusID) && slices.Contains(matches, catalog.BicingInfoID) {
			matches = []string{catalog.BicingStatusID}
			p.note("Bicing denotes station availability. Select station locations explicitly for metadata.")
		}
		switch len(matches) {
		case 0:
			p.block("unknown_dataset", "datasets", "Use search_datasets to resolve "+term+".")
		case 1:
			if !slices.Contains(ids, matches[0]) {
				ids = append(ids, matches[0])
			}
		default:
			p.block("ambiguous_dataset", "datasets", "Specify a city or choose an explicit dataset ID for "+term+".", matches...)
		}
	}
	for _, term := range q.Datasets {
		choose(catalog.Normalize(term))
	}
	var unknown []string
	for i := 0; i < len(words); {
		w := words[i]
		if term, n := l.match(words[i:]); n > 0 {
			if len(q.Datasets) == 0 {
				choose(term)
			}
			i += n
			continue
		}
		if n := cityLength(words[i:], q.City); n > 0 {
			i += n
			continue
		}
		i++
		switch w {
		case "compare", "comparison", "versus", "vs", "wet", "dry", "comparar", "compara", "comparacion", "comparacio", "сравни", "сравнить":
			p.block("comparison_requested", "question", "Use compare_periods with two explicit periods and a circle.")
			return ids
		case "district", "distrito", "districte", "район":
			if i < len(words) && q.District == "" {
				if n, err := strconv.Atoi(words[i]); err == nil {
					q.District = fmt.Sprintf("%02d", n)
					i++
					continue
				}
			}
			if q.District != "" || q.Place != "" {
				continue
			}
			i--
			fallthrough
		case "near", "around", "cerca", "prop", "рядом", "около":
			if i < len(words) && (words[i] == "de" || words[i] == "с") {
				i++
			}
			end := len(words)
			// Keep the search name separate from a trailing city qualifier.
			for n := min(end-i-2, strings.Count(q.City, "-")+1); n > 0; n-- {
				if cityLength(words[end-n:], q.City) == n && slices.Contains([]string{"in", "en", "a", "в"}, words[end-n-1]) {
					end -= n + 1
					break
				}
			}
			for end > i && slices.Contains([]string{"in", "en", "a", "l", "el", "в", "за", "during", "durante", "durant"}, words[end-1]) {
				end--
			}
			name := strings.Join(words[i:end], " ")
			if q.Place == "" {
				q.Place = name
			}
			if name == "" || name == "district" || name == "distrito" || name == "districte" || name == "район" || name != catalog.Normalize(q.Place) {
				p.block("place_required", "place", "Provide the place separately and omit it from the question.")
			}
			i = len(words)
		case "map", "mapa", "карта", "карту", "hourly", "horario", "horaria", "horari", "почасово", "daily", "diario", "diaria", "diari", "ежедневно":
			grain := "snapshot"
			switch w {
			case "hourly", "horario", "horaria", "horari", "почасово":
				grain = "hour"
			case "daily", "diario", "diaria", "diari", "ежедневно":
				grain = "day"
			}
			if q.Grain != "" && q.Grain != grain {
				p.block("conflicting_grain", "grain", "Choose a map or an observation grain.")
			}
			q.Grain = grain
		case "show", "find", "get", "me", "what", "was", "were", "how", "much", "many", "the", "for", "of", "and", "with", "in", "at", "during", "barcelona", "please",
			"muestra", "dame", "cual", "es", "el", "la", "los", "las", "y", "con", "en", "de", "del", "para", "durante",
			"mostra", "d", "dona", "quin", "quina", "els", "les", "l", "i", "amb", "a", "per", "durant",
			"покажи", "найди", "и", "за", "в", "барселоне", "года":
		default:
			unknown = append(unknown, w)
		}
	}
	if len(unknown) != 0 {
		p.block("unrecognized_terms", "question", "Move places and parameters to explicit fields or use datasets. Unrecognized terms are "+strings.Join(unknown, " ")+".")
	}
	if len(ids) == 0 && len(p.Issues) == 0 {
		p.block("dataset_required", "datasets", "Supply at least one source alias or dataset ID.")
	}
	return ids
}

func (p *PlanResult) area(root string, q *PlanRequest, pins map[string]string, profiles []PlanSource) error {
	if q.Place != "" {
		if q.District != "" || q.Lat != 0 || q.Lon != 0 {
			p.block("conflicting_area", "place", "Choose a place, district code or circle.")
			return nil
		}
		lookup := places.Request{Query: q.Place, Limit: 5, City: q.City}
		for _, s := range profiles {
			// Keep named points in the selected editions.
			if s.Points {
				lookup.SnapshotIDs = append(lookup.SnapshotIDs, s.SnapshotID)
			}
		}
		if pin := pins[catalog.DistrictsID]; pin != "" {
			lookup.SnapshotIDs = []string{pin}
		}
		match, err := places.Resolve(root, lookup)
		if err != nil {
			if e, ok := err.(*snapshot.Error); profiles != nil && ok && e.Code == "invalid_request" {
				p.block("place_required", "place", "Choose a profile with named points or supply a circle centre directly.")
				return nil
			}
			if e, ok := err.(*snapshot.Error); ok && e.Code == "ambiguous_edition" {
				p.block("ambiguous_edition", "place", "Resolve the desired place edition separately and supply its circle, or pin the boundary for a district.")
				return nil
			}
			return err
		}
		p.Place = &match
		if match.Status != "resolved" || len(match.Candidates) != 1 {
			p.block("place_"+match.Status, "place", "Resolve one place or supply a district or circle.")
			return nil
		}
		c := match.Candidates[0]
		if c.Kind == "district" {
			q.District = c.District
		} else {
			q.Lat, q.Lon = c.Lat, c.Lon
			p.note("The resolved point is a fixed search centre. Its historical location may differ.")
		}
	}
	if q.District != "" {
		n, err := strconv.Atoi(q.District)
		if err != nil || n < 1 || n > 10 || q.District != fmt.Sprintf("%02d", n) {
			p.block("invalid_district", "district", "Choose a two-digit Barcelona district code from 01 through 10.")
		}
	}
	if q.Radius != 0 || q.Lat != 0 || q.Lon != 0 {
		if q.Radius == 0 {
			p.block("radius_required", "radius_m", "Supply a radius between 1 and 10000 metres.")
		} else if profiles != nil {
			if q.Lat == 0 && q.Lon == 0 && q.Place == "" {
				p.block("center_required", "place", "Provide a named location or a circle centre with latitude and longitude.")
			} else if q.District != "" || !(q.Radius >= 1 && q.Radius <= 10000 && q.Lat >= -90 && q.Lat <= 90 && q.Lon >= -180 && q.Lon <= 180) {
				p.block("invalid_circle", "radius_m", "Use a WGS84 centre and a radius from 1 to 10000 metres.")
			}
		} else if q.District != "" || !(q.Radius >= 1 && q.Radius <= 10000 && q.Lat >= 41.3 && q.Lat <= 41.48 && q.Lon >= 2.05 && q.Lon <= 2.25) {
			p.block("invalid_circle", "radius_m", "Use a Barcelona circle or a district.")
		}
	}
	return nil
}

func (p *PlanResult) chooseEdition(id string, local []snapshot.Snapshot, q PlanRequest, pin string) (snapshot.Snapshot, bool) {
	var candidates []snapshot.Snapshot
	var periods []string
	for _, s := range local {
		m := s.Source
		if id != m.DatasetID || (!fusion.Supported(m) && m.Profile == nil) {
			continue
		}
		period := m.DeclaredMonth
		if m.Profile != nil && m.Profile.Edition != "" {
			period = m.Profile.Edition
		} else if period == "" {
			period = tabular.EditionYear(m)
		}
		if period != "" && !slices.Contains(periods, period) {
			periods = append(periods, period)
		}
		if pin != "" && s.ID != pin {
			continue
		}
		if q.Month != "" && period != "" {
			if kind, _ := fusion.Capability(m); kind == "schools" {
				start, _, _ := snapshot.Month(q.Month, planZone)
				if period != fusion.SchoolEdition(start) {
					continue
				}
			} else if !strings.HasPrefix(q.Month, period) {
				continue
			}
		}
		if q.Year != "" && period != "" && q.Year != period {
			continue
		}
		candidates = append(candidates, s)
	}
	slices.Sort(periods)
	field := "month"
	if len(periods) > 0 && !slices.ContainsFunc(periods, func(v string) bool { return len(v) != 4 }) {
		field = "year"
	}
	if q.Month == "" && q.Year == "" && pin == "" && len(periods) > 1 && (q.Grain != "snapshot" || strings.HasPrefix(id, "pack:")) {
		p.block("period_required", field, "Choose an installed period for "+id+".", periods...)
		return snapshot.Snapshot{}, false
	}
	if len(candidates) == 0 {
		switch {
		case pin != "":
			p.block("incompatible_snapshot", "snapshot_ids", "Pinned snapshot cannot serve this period or observation type for "+id+".", pin)
		case len(periods) > 0:
			p.block("outside_coverage", field, "No installed edition covers this period for "+id+".", periods...)
		default:
			p.block("missing_source", "datasets", "Import a supported local observation or reference for "+id+".", id)
		}
		return snapshot.Snapshot{}, false
	}
	if len(candidates) == 1 {
		return candidates[0], true
	}
	// An identical input can yield several noise indexes. Prefer the
	// richest projection only when the digest and source period agree.
	best := candidates[0]
	var alternatives []string
	rank := []string{snapshot.Transform, snapshot.LevelTransform, snapshot.EnergyTransform}
	same := true
	for _, s := range candidates {
		alternatives = append(alternatives, s.ID)
		a, b := best.Source, s.Source
		if a.Input.SHA256 != b.Input.SHA256 || a.Input.Synthetic != b.Input.Synthetic || a.DeclaredMonth != b.DeclaredMonth || a.Profile != nil || b.Profile != nil {
			same = false
		} else if a.DatasetID == catalog.NoiseID {
			if slices.Index(rank, b.Transform) > slices.Index(rank, a.Transform) {
				best = s
			}
		} else if a.Transform != b.Transform || a.IndexSHA256 != b.IndexSHA256 || a.Parser != b.Parser {
			same = false
		}
	}
	if same {
		p.note("Equivalent input bytes for " + id + " use " + best.Source.Transform + " and deterministic snapshot ID ordering.")
		return best, true
	}
	p.block("ambiguous_edition", "snapshot_ids", "Pin an edition for "+id+".", alternatives...)
	return snapshot.Snapshot{}, false
}

func (p *PlanResult) selectSources(q PlanRequest, ids []string, local []snapshot.Snapshot, pins map[string]string) {
	for _, id := range ids {
		p.Sources = append(p.Sources, PlanSource{DatasetID: id, Reason: "Requested dataset"})
	}
	add := func(id, reason string) {
		if !slices.ContainsFunc(p.Sources, func(s PlanSource) bool { return s.DatasetID == id }) {
			p.Sources = append(p.Sources, PlanSource{DatasetID: id, Reason: reason})
		}
	}
	if q.District != "" {
		add(catalog.DistrictsID, "District boundary polygon")
		if p.Place != nil && p.Place.Status == "resolved" {
			id := p.Place.Candidates[0].SnapshotID
			if pin := pins[catalog.DistrictsID]; pin != "" && pin != id {
				p.block("conflicting_district", "snapshot_ids", "Pin the same polygon used to resolve the district.", id)
			}
			pins[catalog.DistrictsID] = id
		}
	}
	var bytes int64
	var first *snapshot.Manifest
	// Dependencies appended during iteration go through identical checks.
	for i := 0; i < len(p.Sources); i++ {
		id := p.Sources[i].DatasetID
		s, ok := p.chooseEdition(id, local, q, pins[id])
		if !ok {
			continue
		}
		m := s.Source
		bytes += m.Bytes
		src := &p.Sources[i]
		src.SnapshotID = s.ID
		src.Kind, src.Grain = fusion.Capability(m)
		src.cite(m)
		if first == nil {
			first = &m
		}
		if m.Input.Synthetic != first.Input.Synthetic || p.Place != nil && p.Place.Synthetic != m.Input.Synthetic {
			p.block("mixed_sources", "snapshot_ids", "Use only synthetic snapshots or only publisher snapshots.")
		}
		if m.Profile != nil {
			src.City, src.DateColumn = m.Profile.City, m.Profile.Date
			src.Edition, src.Points = m.Profile.Edition, places.SupportsGeoJSON(m)
			src.Stations = m.Profile.Stations
			if src.Kind == "power" {
				p.note("NASA POWER is gridded hourly reanalysis for a fixed municipal reference point. It supplies no station or distance and does not replace missing observations.")
			} else if m.Transform == weather.PowerVersion {
				p.block("pack_scope", "datasets", "Choose an identified NASA POWER release.")
			}
			if src.Kind == "" {
				src.Kind = "pack"
				if m.Transform == weather.Version && len(m.Profile.Stations) > 0 {
					src.Kind, src.Grain = "pack-weather", "hour"
				}
			}
			if src.Kind == "xema" && (q.Radius != 0 || q.PairRadius != 0) {
				add("pack:"+src.City+":xema-stations", "Locate the selected station by code in the same city's XEMA directory")
			}
			continue
		}
		if m.Transform == snapshot.Transform {
			p.note("The noise index records reporting presence only. Noise levels require a levels or energy index.")
		}
		if m.Transform == tabular.Version && m.DeclaredMonth == "" && tabular.EditionYear(m) == "" && src.Grain != "" {
			p.note("Whole-file sources need a row-level period check during execution.")
		}
		if q.District == "" && q.Radius == 0 || src.Grain == "" {
			continue
		}
		switch src.Kind {
		case "noise":
			add(catalog.EquipmentID, "Match noise monitors to dated installations for this month")
		case "bicing":
			add(catalog.BicingInfoID, "Match station availability to observed location runs for this month")
		case "traffic":
			add(catalog.RoadGeometryID, "Match road state IDs to section geometry")
		case "gauge-values":
			add(catalog.GaugeSitesID, "Match counters to sites from the same year")
		case "xema", "daily":
			if !q.Context || slices.Contains(ids, "pack:barcelona:power") || pins[catalog.WeatherStationsID] != "" || slices.Contains(ids, catalog.WeatherStationsID) {
				add(catalog.WeatherStationsID, "Locate the selected weather station inside the area")
			} else {
				p.note("Weather is time-only context outside the area filter.")
			}
		case "agenda", "culture", "auditoriums":
			p.note("Point locations come from the selected records. Missing locations remain unlocated.")
		default:
			if src.Kind == "incidents" && q.District != "" {
				continue
			}
			if q.Context {
				p.note(src.Kind + " is time-only context and ignores the area filter.")
			} else {
				p.block("context_required", "include_context", src.Kind+" lacks the requested geometry. Allow time-only context or change the selection.")
			}
		}
	}
	for _, pin := range q.SnapshotIDs {
		if !slices.ContainsFunc(p.Sources, func(s PlanSource) bool { return pins[s.DatasetID] == pin }) {
			p.block("unused_snapshot", "snapshot_ids", "Remove the unused pin or select its dataset.", pin)
		}
	}
	if len(p.Sources) > 14 || bytes > 384<<20 {
		p.block("budget_exceeded", "datasets", "Use at most 14 snapshots totalling at most 384 MiB.")
	}
}

func (p *PlanResult) planProfile(q PlanRequest, s PlanSource) {
	if s.Kind == "pack-weather" || s.Kind == "xema" || s.Kind == "power" {
		if q.Month == "" {
			p.block("period_required", "month", "Choose an installed weather month in YYYY-MM format.")
			return
		}
		if q.Grain != "" && q.Grain != "hour" || q.Radius != 0 {
			p.block("pack_scope", "grain", "Weather coverage uses one monthly capture at hourly resolution. Omit area and other grains.")
			return
		}
		start, end, _ := snapshot.Month(q.Month, planZone)
		p.Status, p.Tool = "ready", "get_weather_coverage"
		p.WeatherArguments = &hourly.Request{SnapshotID: s.SnapshotID, Start: start.Format(time.RFC3339), End: end.Format(time.RFC3339), Timezone: planZone, Grain: "hour"}
		if s.Kind == "power" {
			p.note("Coverage counts hours with model values. Missing precipitation cannot be classified as dry.")
		} else {
			p.note("Execution checks hourly temperature and precipitation coverage per station. Missing rain readings are not dry hours.")
		}
		return
	}
	timed := q.Month != "" || q.Year != "" && s.Edition == ""
	if s.Edition != "" {
		p.note("The year identifies the selected edition. It does not establish a calendar year of observations.")
	}
	if q.Grain != "" && q.Grain != "snapshot" {
		p.block("pack_scope", "grain", "This table supports a raw page or a point inventory. Omit the observation grain.")
		return
	}
	if q.Grain == "snapshot" || q.Radius != 0 {
		if timed || !s.Points {
			p.block("pack_scope", "datasets", "A map needs a point profile and cannot filter observations by date. Use query_data separately for date filters.")
			return
		}
		p.Status, p.Tool = "ready", "get_geojson"
		p.MapArguments = &places.MapRequest{SnapshotID: s.SnapshotID, Lat: q.Lat, Lon: q.Lon, Radius: q.Radius}
		p.note("This map shows recorded locations. Missing coordinates and historical validity require separate checks.")
		return
	}
	d := &native.DataRequest{SnapshotID: s.SnapshotID}
	if timed {
		if s.DateColumn == "" {
			p.block("pack_date_required", "month", "This table has no declared date column. Omit the period for raw records.")
			return
		}
		period := q.Month + q.Year
		d.Filter, d.Equals, d.Prefix = s.DateColumn, &period, true
		p.note("Date selection matches the literal prefix of validated calendar dates. Empty dates are excluded.")
	} else {
		p.note("Returns an unfiltered page from the selected local table.")
	}
	p.Status, p.Tool, p.DataArguments = "ready", "query_data", d
}

func (p *PlanResult) executable(q PlanRequest) {
	area := q.District != "" || q.Radius != 0 || q.PairRadius != 0
	timed := q.Month != "" || q.Year != ""
	j := fusion.Request{Grain: q.Grain, Timezone: planZone, Lat: q.Lat, Lon: q.Lon, Radius: q.Radius, PairRadius: q.PairRadius, District: q.District, Clock: q.Clock, Station: q.Station, Context: q.Context}
	grains := []string{"hour", "day", "month", "year"}
	finest := len(grains)
	var road bool
	var stations, kinds []string
	for _, s := range p.Sources {
		kinds = append(kinds, s.Kind)
		j.IDs = append(j.IDs, s.SnapshotID)
		if s.Grain != "" {
			finest = min(finest, slices.Index(grains, s.Grain))
		}
		switch s.Kind {
		case "traffic", "travel":
			road = true
		case "xema", "daily":
			stations = s.Stations
			if s.City == "" {
				stations = []string{"D5", "X4", "X8"}
			}
		}
	}
	if road && j.Clock != planZone {
		p.block("road_clock_required", "road_clock", "Confirm the local interpretation of unzoned road timestamps.", planZone)
	} else if !road && j.Clock != "" {
		p.block("unused_road_clock", "road_clock", "Remove road_clock or select road observations.")
	} else if road {
		p.note("Road timestamps use the supplied Europe/Madrid wall clock.")
	}
	if len(stations) == 1 && j.Station == "" {
		j.Station = stations[0]
		p.note("The selected monthly XEMA capture contains one station code, " + j.Station + ".")
	}
	if len(stations) > 0 && !slices.Contains(stations, j.Station) {
		p.block("station_required", "weather_station", "Choose one station from the selected capture.", stations...)
	} else if len(stations) == 0 && j.Station != "" {
		p.block("unused_station", "weather_station", "Remove weather_station or select XEMA or daily weather.")
	}
	if j.Grain == "" {
		if finest == len(grains) {
			j.Grain = "snapshot"
		} else {
			j.Grain = grains[finest]
			if q.Year != "" && j.Grain == "hour" {
				j.Grain = "day"
			}
		}
	}
	if j.Grain == "snapshot" {
		if !area || timed {
			p.block("inventory_area", "grain", "Use snapshot with one area and no calendar period.")
		}
		for _, s := range p.Sources {
			if !slices.Contains([]string{"road-map", "gauge-sites", "districts", "stations", "agenda", "culture", "auditoriums", "schools", "air", "xema-stations"}, s.Kind) {
				p.block("unsupported_inventory", "datasets", "Select a spatial inventory or use an observation period for "+s.Kind+".")
			}
		}
		p.note("Spatial inventory ignores observation and event dates within the selected editions.")
	} else {
		if !timed {
			p.block("period_required", "month", "Choose an explicit YYYY-MM month or a whole year for annual editions.")
		} else if q.Month != "" {
			start, end, _ := snapshot.Month(q.Month, planZone)
			j.Start, j.End = start.Format(time.RFC3339), end.Format(time.RFC3339)
			if j.Grain == "year" {
				p.block("annual_period_required", "year", "Use a full year with year grain.")
			}
		} else {
			start, _, _ := snapshot.Month(q.Year+"-01", planZone)
			j.Start, j.End = start.Format(time.RFC3339), start.AddDate(1, 0, 0).Format(time.RFC3339)
		}
		if slices.Index(grains, j.Grain) < finest {
			p.block("unsupported_grain", "grain", "At least one observation must support the requested grain.", grains[finest:]...)
		}
		for _, s := range p.Sources {
			if slices.Index(grains, s.Grain) > slices.Index(grains, j.Grain) {
				p.note(s.Kind + " stays in separate " + s.Grain + " intervals and cannot count toward joint buckets.")
			}
		}
		p.note("Calendar windows in Europe/Madrid include the start and exclude the end.")
		p.note("Execution checks coverage. Empty buckets and missing precipitation cannot establish measured zeros.")
	}
	if area {
		p.note("Area matching uses the supplied geometry. Historical applicability may be unknown.")
		if slices.Contains(kinds, "power") {
			if err := fusion.ValidatePowerScope(j, kinds); err != nil {
				if !q.Context {
					p.block("context_required", "include_context", err.Error())
				} else {
					p.block("geometry_required", "datasets", err.Error())
				}
			} else {
				p.note("POWER is time-only context. The area and proximity filters apply solely to the other layers.")
			}
		}
	}
	if len(p.Issues) > 0 {
		return
	}
	if err := fusion.ValidatePlan(j); err != nil {
		p.block("invalid_join", "grain", err.Error())
		return
	}
	p.Status, p.Tool, p.Arguments = "ready", "join_sources", &j
}

// PlanQuery discovers local sources and builds an executable request. It
// never performs a join, downloads data or creates an evidence receipt.
func PlanQuery(root string, q PlanRequest) (PlanResult, error) {
	return planContext(context.Background(), root, q)
}
func planContext(ctx context.Context, root string, q PlanRequest) (PlanResult, error) {
	p := PlanResult{Version: "plan_query/v1", Status: "blocked"}
	if !slices.Contains([]string{"", "en", "es", "ca", "ru"}, q.Language) || len(q.Datasets) > 14 || len(q.SnapshotIDs) > 14 || len([]rune(q.Question)) > 160 {
		return PlanResult{}, &snapshot.Error{Code: "invalid_request", Message: "Expected a supported language, up to 14 datasets or pins, and a question up to 160 characters."}
	}
	local, err := snapshot.List(root)
	if err != nil {
		return PlanResult{}, err
	}
	slices.SortFunc(local, func(a, b snapshot.Snapshot) int { return strings.Compare(a.ID, b.ID) })
	pins := map[string]string{}
	var nested []string
	for _, pin := range q.SnapshotIDs {
		i := slices.IndexFunc(local, func(s snapshot.Snapshot) bool { return s.ID == pin })
		if i < 0 {
			nested = append(nested, pin)
			continue
		}
		id := local[i].Source.DatasetID
		if pins[id] != "" {
			p.block("duplicate_pin", "snapshot_ids", "Pin just one edition per dataset.", pins[id], pin)
		}
		pins[id] = pin
	}
	p.day(&q)
	words := p.calendar(&q)
	p.identifyCity(&q, words, local, pins)
	if len(p.Issues) > 0 {
		return p, nil
	}
	ids := p.topics(&q, words, planningLexicon(q.Language, q.City, local), pins)
	if len(p.Issues) > 0 {
		return p, nil
	}
	if handled, err := p.mobility(ctx, root, q, ids, local, pins, nested); handled || err != nil {
		return p, err
	}
	// Aliases can identify a city after the explicit city and pin checks.
	// Only the Barcelona POWER model can accompany native Barcelona layers.
	for _, s := range local {
		m := s.Source
		if m.Profile == nil || !slices.Contains(ids, m.DatasetID) {
			continue
		}
		q.City = m.Profile.City
		if q.City == "barcelona" && len(ids) > 1 && weather.IsPower(m) {
			continue
		}
		if slices.ContainsFunc(ids, func(id string) bool { return !strings.HasPrefix(id, "pack:"+q.City+":") }) {
			p.block("conflicting_city", "datasets", "Select profiles from one pack without native Barcelona sources.")
			return p, nil
		}
		err := p.planCity(root, q, ids, local, pins)
		return p, err
	}
	if q.PairRadius != 0 {
		p.block("pack_scope", "pair_radius_m", "Choose municipal point layers for proximity pairs.")
		return p, nil
	}
	if err := p.area(root, &q, pins, nil); err != nil {
		return PlanResult{}, err
	}
	if len(p.Issues) > 0 {
		return p, nil
	}
	p.selectSources(q, ids, local, pins)
	if len(p.Issues) == 0 {
		p.executable(q)
	}
	return p, nil
}

// Plan checks the target reader against the configured invocation scope.
func Plan(ctx context.Context, cfg *inventory.Configuration, root string, q PlanRequest) (PlanResult, error) {
	p, err := planContext(ctx, root, q)
	if err == nil && p.Status == "ready" && !slices.Contains(cfg.Tools, p.Tool) {
		blocked := PlanResult{Status: "blocked", Version: p.Version, Sources: p.Sources}
		if cfg.Profile == inventory.UniversalProfile {
			blocked.block("tool_required", "datasets", "Enable "+p.Tool+" on the planner store to execute this request.")
			return blocked, nil
		}
		blocked.block("profile_required", "datasets", "Enable the all profile to call "+p.Tool+".")
		return blocked, nil
	}
	if err == nil && p.Status == "ready" {
		// Bind both the proposed operation and reviewed request. Replanning
		// produces a new ID if an edition or an assumption changes.
		b, e := json.Marshal(struct {
			Request PlanRequest
			Plan    PlanResult
		}{q, p})
		if e != nil {
			return PlanResult{}, e
		}
		p.PlanID = snapshot.Hash(b)
	}
	return p, err
}
