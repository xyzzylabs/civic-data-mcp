// Package packs describes trusted sources supplied at process startup.
// No client argument can add a host, a file path or a parser.
package packs

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs/catalonia"
	"github.com/xyzzylabs/civic-data-mcp/internal/places"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
	"github.com/xyzzylabs/civic-data-mcp/internal/weather"
)

//go:embed barcelona.json
var barcelona []byte

type Pack struct {
	Name     string   `json:"name,omitempty"`
	Code     string   `json:"municipality_code,omitempty"`
	Version  string   `json:"version"`
	City     string   `json:"city"`
	Timezone string   `json:"timezone"`
	Sources  []Source `json:"sources"`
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

func Load(path string) (Pack, error) {
	if path == "" {
		p, err := decode(bytes.NewReader(barcelona))
		p.Name, p.Code = "Barcelona", "08019"
		return p, err
	}
	f, err := os.Open(path)
	if err != nil {
		return Pack{}, invalid("cannot open operator pack")
	}
	defer f.Close()
	return decode(f)
}

func decode(r io.Reader) (Pack, error) {
	var p Pack
	b, err := io.ReadAll(io.LimitReader(r, 2<<20+1))
	if err != nil || len(b) > 2<<20 || !tabular.UniqueJSON(b) {
		return Pack{}, invalid("expected a single pack up to 2 MiB with unique field names")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || p.Version != "civic-pack/v1" || !slug.MatchString(p.City) || len(p.Sources) == 0 || len(p.Sources) > 256 || p.Timezone == "" || p.Timezone == "Local" {
		return Pack{}, invalid("expected civic-pack/v1, city slug, timezone and 1 to 256 sources")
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

// Library exposes the bundled cities together. An explicit operator pack
// replaces the entire list so it cannot silently enable any other downloads.
func Library(path string) ([]Pack, error) {
	p, err := Load(path)
	if err != nil {
		return nil, err
	}
	library := []Pack{p}
	if path != "" {
		return library, nil
	}
	files, err := catalonia.Files.ReadDir(".")
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for _, s := range p.Sources {
		keys[s.Key] = true
	}
	for _, f := range files {
		b, err := catalonia.Files.ReadFile(f.Name())
		if err != nil {
			return nil, err
		}
		city, err := decode(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		if city.City+".json" != f.Name() || city.Name == "" || len(city.Code) != 5 || city.City == p.City {
			return nil, invalid("invalid bundled city")
		}
		for _, s := range city.Sources {
			if keys[s.Key] || !strings.HasPrefix(s.Key, city.City+"-") {
				return nil, invalid("invalid bundled source key")
			}
			keys[s.Key] = true
		}
		library = append(library, city)
	}
	return library, nil
}

// Import installs the exact local edition declared by one operator pack key.
// Only this CLI path accepts a file. Remote refresh is a separate operation.
func Import(root, packPath, key, archive string) (snapshot.Snapshot, error) {
	if packPath == "" || archive == "" || key == "" {
		return snapshot.Snapshot{}, invalid("supply a pack, source key and local archive")
	}
	p, err := Load(packPath)
	if err != nil {
		return snapshot.Snapshot{}, err
	}
	s, ok := p.Find(key)
	if !ok || filepath.Base(archive) != s.Input.File {
		return snapshot.Snapshot{}, invalid("expected a registered source key and matching archive basename")
	}
	if info, err := os.Lstat(archive); err != nil || !info.Mode().IsRegular() {
		return snapshot.Snapshot{}, invalid("expected a local regular file")
	}
	return snapshot.ImportPinned(root, archive, s.Month, s.Adapter(), s.Input, s.AccessDate)
}
