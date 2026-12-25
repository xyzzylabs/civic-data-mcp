// Package tabular reads registered captures at their native resolution.
// Raw cells and source codes are preserved separately from sensor aggregates.
package tabular

import (
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const Version = "source-table/v1"
const maxBytes = 48 << 20

var meanings = map[string]string{
	"travel":       "Unzoned itinerary timestamps. infoDisponible marks availability. Keep current, forecast and future travel times separate. Units and road geometry correspondence unverified.",
	"traffic":      "Unzoned road section timestamps. Current and predicted states are categorical. Zero can mean no data. Do not average state codes.",
	"road-map":     "Street section polylines. Coordenades lists longitude, latitude pairs. Historical applicability unverified.",
	"city-air":     "Station and pollutant by date. H01 to H24 are source slots with corresponding V flags. Verify units, flag meaning and clock convention before combining.",
	"gauge-sites":  "Annual gauge inventory. Coordinates and gauge descriptions. IDs can include source whitespace.",
	"gauge-values": "Monthly day-type indicators by gauge. No hourly observations.",
	"electricity":  "Postal code, sector, date and source time band. Keep unspecified bands distinct. No hourly disaggregation.",
	"incidents":    "Monthly municipal incident counts by source category and geography.",
	"agenda":       "Published agenda rows. Listings can repeat by attribute. Private contact and free-form attribute columns excluded from queries. No occurrence inference.",
	"concerts":     "Annual venue indicators. Interpret Valor with Indicador.",
	"auditoriums":  "Annual auditorium indicators with venue and location. Interpret Valor with Indicador.",
	"festivities":  "Municipal festivity records with reported date ranges. Dates do not establish occurrence.",
	"festivals":    "Festival records and attendance indicators. Date ranges may span venues.",
	"merce":        "Aggregate La Merce attendance indicators by activity.",
	"grec":         "Aggregate Grec indicators by genre. Interpret Valor with Indicador.",
	"passengers":   "Monthly port passenger statistics by source category.",
	"vessels":      "Monthly vessel calls and gross tonnage by source category.",
	"culture":      "Published regional listings by location. Start dates and free-form schedules are source fields only.",
	"local":        "Local holiday listings. Source nulls and repeated dates can occur.",
	"region":       "Regional holiday listings. Multiple rows can refer to one date.",
	"stations":     "XEMA station directory. Coordinates alone do not establish operating periods.",
	"variables":    "XEMA variable dictionary with source units and decimals.",
	"air-summary":  "Regional station-pollutant record counts from an aggregate export. No hourly concentration values.",
	"districts":    "District boundaries. Source WKT plus derived WGS84 geometry and bounds. Historical applicability unverified.",
	"holidays":     "All-day holiday records. DTEND is exclusive. No date extrapolation.",
	"league":       "Third-party football fixture results by season. DateUtc is the published UTC timestamp. No independent confirmation.",
	"socrata":      "Socrata catalogue fields only. One row per column in the source definition.",
	"ckan":         "CKAN catalogue resources only. One row per distribution. Resource availability unverified.",
}

type Index struct {
	Kind    string   `json:"kind"`
	Year    string   `json:"edition_year,omitempty"`
	Columns []string `json:"columns"`
	Empty   []int    `json:"empty_cells"`
	Rows    int      `json:"rows"`
}

// Adapter selects only explicit editions. A filename never proves origin.
func Adapter(file string) (snapshot.Adapter, bool) {
	e, ok := editions[file]
	if !ok {
		return snapshot.Adapter{}, false
	}
	return snapshot.Adapter{WholeFile: e.month == "", Zone: "Europe/Madrid", Describe: e.describe, Read: read}, true
}

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }

func (e edition) describe(p snapshot.Pin, start time.Time) (snapshot.Manifest, error) {
	var m snapshot.Manifest
	pub := catalog.PublisherFor(e.id)
	if pub == "" || meanings[e.kind] == "" || editions[p.File] != e || e.month != "" && start.Format("2006-01") != e.month {
		return m, fail("unsupported_edition", "expected a registered file and matching edition")
	}
	if p.Synthetic {
		pub = "Synthetic fixture"
		p.URL, p.Catalogue = "", ""
	} else if p.URL != e.url || p.Catalogue != "" && p.Catalogue != e.catalogue {
		return m, fail("unsupported_edition", "source URL or catalogue differs from the registered edition")
	}
	dist := p.File
	if _, rest, ok := strings.Cut(e.url, "/resource/"); ok && strings.Contains(rest, "/download") {
		dist, _, _ = strings.Cut(rest, "/")
	}
	encoding := "UTF-8"
	if e.kind == "agenda" {
		encoding = "UTF-16LE"
	}
	m = snapshot.Manifest{Publisher: pub, DatasetID: e.id, DistributionID: dist, Input: p, FinalURL: "unknown", Member: p.File, Encoding: encoding, Measurement: meanings[e.kind],
		Parser: "native-" + e.kind + "/v1", Transform: Version, IndexSchema: "Registered columns in source order or documented projection, aligned empty cell counts and total records. Month is an edition selector only. No timezone conversion.",
		Rights: "Local analysis only. Check publisher terms before redistribution."}
	if p.Synthetic {
		m.Rights = "Generated fixture only."
	}
	return m, nil
}

func read(f *os.File, m *snapshot.Manifest, _, _ time.Time) (any, error) {
	if m.Bytes > int64(tableByteLimit(*m)) {
		return nil, fail("budget_exceeded", "native table exceeds 48 MiB")
	}
	b, err := io.ReadAll(io.NewSectionReader(f, 0, m.Bytes))
	if err != nil || int64(len(b)) != m.Bytes {
		return nil, fail("storage_error", "cannot read staged table")
	}
	idx, err := scan(*m, b, nil)
	if err != nil {
		return nil, err
	}
	// The Barcelona month selects the capture. It does not establish a
	// timezone for native source labels, date bands or calendar days.
	m.Timezone = ""
	if idx.Kind == "league" {
		m.Timezone = "UTC"
	}
	m.Counts.Rows = idx.Rows
	m.Clock.Total = idx.Rows
	m.Columns = strings.Join(idx.Columns, ",")
	return idx, nil
}

func Decode(m snapshot.Manifest, b []byte) (Index, error) {
	var idx Index
	if m.Transform != Version {
		return idx, fail("unsupported_edition", "use describe_dataset to select a compatible operation")
	}
	e, ok := editions[m.Input.File]
	if m.Profile != nil {
		if ValidateProfile(m.Input.File, m.Profile) != nil || m.Parser != packParser || !strings.HasPrefix(m.DatasetID, "pack:"+m.Profile.City+":") {
			return idx, fail("schema_changed", "invalid frozen pack profile")
		}
		e, ok = edition{id: m.DatasetID, kind: "pack-table", month: m.DeclaredMonth, year: m.Profile.Edition}, true
	}
	if !ok || e.id != m.DatasetID || e.month != m.DeclaredMonth || json.Unmarshal(b, &idx) != nil || (m.Profile != nil && !slices.Equal(idx.Columns, m.Profile.Columns)) || idx.Kind != e.kind || idx.Year != e.year || idx.Rows < 1 || idx.Rows != m.Counts.Rows || len(idx.Empty) != len(idx.Columns) || len(idx.Columns) == 0 || strings.Join(idx.Columns, ",") != m.Columns {
		return Index{}, fail("schema_changed", "invalid table index")
	}
	return idx, nil
}
