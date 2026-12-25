// Package regions validates operator-supplied source packs without embedding a catalog.
// No client argument can add a host, a file path or a parser.
package regions

import (
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/places"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

type Pack struct {
	CityAliases []string          `json:"city_aliases,omitempty"`
	Name        string            `json:"name,omitempty"`
	Code        string            `json:"municipality_code,omitempty"`
	Version     string            `json:"version"`
	City        string            `json:"city"`
	Timezone    string            `json:"timezone"`
	Sources     []Source          `json:"sources"`
	Catalog     []catalog.Dataset `json:"catalog,omitempty"`
}
type Source struct {
	Key        string            `json:"key"`
	DatasetID  string            `json:"dataset_id"`
	AccessDate string            `json:"access_date"`
	Publisher  string            `json:"publisher,omitempty"`
	Input      snapshot.Pin      `json:"input"`
	Month      string            `json:"month,omitempty"`
	Energy     bool              `json:"energy,omitempty"`
	Profile    *snapshot.Profile `json:"profile,omitempty"`
}

func Native(file string, energy, levels bool) snapshot.Adapter {
	if energy {
		return noise.EnergyProfile
	}
	if levels {
		return noise.LevelProfile
	}
	if a, ok := tabular.Adapter(file); ok {
		return a
	}
	if a, ok := places.Adapter(file); ok {
		return a
	}
	switch {
	case strings.HasSuffix(file, ".7z"):
		return bicing.Profile
	case file == weather.PortRollingFile || strings.HasSuffix(file, weather.PortSuffix):
		return weather.PortAdapter
	case strings.HasSuffix(file, weather.DailySuffix):
		return weather.DailyAdapter
	case strings.HasSuffix(file, ".csv"):
		return equipment.Adapter
	case strings.HasSuffix(file, ".json"):
		return weather.Adapter
	}
	return noise.Profile
}

func (s Source) Adapter() snapshot.Adapter {
	if s.Profile != nil {
		if s.Profile.Power != nil {
			return weather.PowerAdapter(s.DatasetID, s.Profile)
		}
		if len(s.Profile.Stations) > 0 {
			return weather.CityAdapter(s.DatasetID, s.Profile)
		}
		a := tabular.PackAdapter(s.DatasetID, s.Publisher, s.Profile)
		if s.Month != "" && s.Profile.Date != "" {
			// Monthly tables validate the date label on every row. They do not infer a clock.
			a.WholeFile = false
			a.Zone = "UTC"
		}
		return a
	}
	return Native(s.Input.File, s.Energy, false)
}

func (p Pack) Find(key string) (Source, bool) {
	for _, s := range p.Sources {
		if s.Key == key {
			return s, true
		}
	}
	return Source{}, false
}

var slug = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{0,95}$")
var municipality = regexp.MustCompile("^[0-9]{5}$")
var filename = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,159}$")

func invalid(m string) error { return &snapshot.Error{Code: "invalid_pack", Message: m} }

// ValidURL also applies to every redirect. Never persist credentials.
func ValidURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 4096 || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Port() != "" || u.Fragment != "" || strings.ContainsAny(raw, " \t\r\n\\") {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	if u.Host == "power.larc.nasa.gov" && u.Path == "/api/temporal/hourly/point" {
		return weather.ValidPowerURL(raw)
	}
	for k := range q {
		switch k {
		case "id", "format", "delimiter", "encoding", "data_format", "Any", "$select", "$where", "$order", "$limit", "$group", "$offset", "rows", "q", "start":
		default:
			return false
		}
	}
	return true
}

// Decode checks a single operator-supplied civic-pack/v1 document. It
// validates each mapping against its reader without opening any source.
func Decode(r io.Reader) (Pack, error) {
	// Distinguish invalid null values from omitted optional fields.
	var doc struct {
		Pack
		CityAliases json.RawMessage `json:"city_aliases"`
		Code        json.RawMessage `json:"municipality_code"`
	}
	b, err := io.ReadAll(io.LimitReader(r, 2<<20+1))
	if err != nil || len(b) > 2<<20 || !tabular.UniqueJSON(b) {
		return Pack{}, invalid("expected a single pack up to 2 MiB with unique field names")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&doc) != nil {
		return Pack{}, invalid("invalid regional pack schema")
	}
	p := doc.Pack
	if p.Version != "civic-pack/v1" || !slug.MatchString(p.City) || len(p.Sources) == 0 || len(p.Sources) > 256 || p.Timezone == "" || p.Timezone == "Local" {
		return Pack{}, invalid("expected civic-pack/v1, city slug, timezone and 1 to 256 sources")
	}
	if doc.CityAliases != nil {
		if json.Unmarshal(doc.CityAliases, &p.CityAliases) != nil || p.CityAliases == nil {
			return Pack{}, invalid("expected an array of city aliases")
		}
		if _, err := cityAliases([]Pack{p}); err != nil {
			return Pack{}, err
		}
	}
	if len(p.Catalog) > 0 && (p.City != "barcelona" || catalog.Validate(p.Catalog) != nil) {
		return Pack{}, invalid("invalid regional catalog")
	}
	for _, entry := range p.Catalog {
		if !ValidURL(entry.URL) {
			return Pack{}, invalid("invalid regional catalog URL")
		}
	}
	if doc.Code != nil && (json.Unmarshal(doc.Code, &p.Code) != nil || !municipality.MatchString(p.Code)) {
		return Pack{}, invalid("expected a five-digit municipality code")
	}
	if p.Name != "" && (len(p.Name) > 160 || strings.TrimSpace(p.Name) == "" || strings.IndexFunc(p.Name, unicode.IsControl) >= 0) {
		return Pack{}, invalid("invalid city name")
	}
	if _, err := time.LoadLocation(p.Timezone); err != nil {
		return Pack{}, invalid("invalid timezone")
	}
	seen := map[string]bool{}
	for i := range p.Sources {
		s := &p.Sources[i]
		pin := s.Input
		if seen[s.Key] || !slug.MatchString(s.Key) {
			return Pack{}, invalid("invalid or duplicate source key")
		}
		seen[s.Key] = true
		bad := invalid("invalid source or incompatible adapter for " + s.Key)
		if !filename.MatchString(pin.File) || !snapshot.DigestPattern.MatchString(pin.SHA256) || pin.Synthetic || !ValidURL(pin.URL) || pin.Catalogue != "" && !ValidURL(pin.Catalogue) {
			return Pack{}, bad
		}
		if _, err := time.Parse(time.DateOnly, s.AccessDate); err != nil {
			return Pack{}, bad
		}
		if s.Profile != nil {
			if s.Profile.City != "" && s.Profile.City != p.City || s.Energy || strings.TrimSpace(s.Publisher) == "" || len(s.Publisher) > 160 || !strings.HasPrefix(s.DatasetID, "pack:"+p.City+":") || !slug.MatchString(strings.TrimPrefix(s.DatasetID, "pack:"+p.City+":")) {
				return Pack{}, bad
			}
			s.Profile.City = p.City
			if s.Profile.Power != nil && (s.Publisher != weather.PowerPublisher || p.Timezone != "Europe/Madrid") {
				return Pack{}, bad
			}
			if len(s.Profile.Stations) > 0 && (p.Timezone != "Europe/Madrid" || s.Publisher != "Servei Meteorològic de Catalunya" || s.DatasetID != "pack:"+p.City+":xema") {
				return Pack{}, bad
			}
			if len(s.Profile.Stations) == 0 {
				s.Profile.Stations = nil
			}
			if len(s.Profile.RequiredValues) == 0 {
				s.Profile.RequiredValues = nil
			}
			// Canonicalize empty optional containers before comparing frozen manifests.
			if len(s.Profile.Aliases) == 0 {
				s.Profile.Aliases = nil
			}
			if len(s.Profile.KeyColumns) == 0 {
				s.Profile.KeyColumns = nil
			}
			if size, _ := json.Marshal(s.Profile); len(size) > 32<<10 {
				return Pack{}, bad
			}
		} else if p.City != "barcelona" || p.Timezone != "Europe/Madrid" || s.Publisher != "" || s.Energy && filepath.Ext(pin.File) != ".zip" {
			return Pack{}, bad
		}
		a := s.Adapter()
		var start time.Time
		if a.WholeFile != (s.Month == "") {
			return Pack{}, bad
		}
		if s.Month != "" {
			start, _, err = snapshot.Month(s.Month, a.Zone)
			if err != nil {
				return Pack{}, bad
			}
		}
		m, err := a.Describe(pin, start)
		if err != nil || m.DatasetID != s.DatasetID || m.Input.URL != pin.URL {
			return Pack{}, bad
		}
	}
	return p, nil
}

// DecodeAll keeps operator order. The first configured city is the default.
// Reject ambiguity before exposing any city, even if a later document fails.
func DecodeAll(raw [][]byte) ([]Pack, error) {
	lib := make([]Pack, 0, len(raw))
	cities, codes, keys := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, doc := range raw {
		p, err := Decode(bytes.NewReader(doc))
		if err != nil {
			return nil, err
		}
		if cities[p.City] || p.Code != "" && codes[p.Code] {
			return nil, invalid("duplicate city or municipality code")
		}
		cities[p.City] = true
		if p.Code != "" {
			codes[p.Code] = true
		}
		for _, s := range p.Sources {
			if keys[s.Key] {
				return nil, invalid("duplicate source key across packs")
			}
			keys[s.Key] = true
		}
		lib = append(lib, p)
	}
	if _, err := cityAliases(lib); err != nil {
		return nil, err
	}
	return lib, nil
}

// Reject collisions after the same case, accent and punctuation folding
// used by the query tools. Pack order must not decide which city wins.
func cityAliases(lib []Pack) (map[string]string, error) {
	reserved := make(map[string]bool, len(lib))
	for _, p := range lib {
		for _, s := range []string{p.City, p.Name, p.Code} {
			reserved[catalog.CityKey(s)] = true
		}
	}
	aliases := map[string]string{}
	for _, p := range lib {
		if len(p.CityAliases) > 32 {
			return nil, invalid("too many city aliases")
		}
		for _, s := range p.CityAliases {
			if len(s) > 160 || s != strings.TrimSpace(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
				return nil, invalid("invalid city alias")
			}
			key := catalog.CityKey(s)
			if key == "" || reserved[key] || aliases[key] != "" {
				return nil, invalid("ambiguous or invalid city alias")
			}
			aliases[key] = p.City
		}
	}
	return aliases, nil
}
