// Package equipment maps Barcelona noise installation IDs to coordinates
// on local calendar dates recorded in the municipal equipment register.
package equipment

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	Filename = "XarxaSoroll_EquipsMonitor_Soroll.csv"
	Version  = "noise-equipment/v1"
	Header   = "Id_Instal,Codi_Carrer,Tipus_Via,Nom_Carrer,Num_Carrer,Codi_Barri,Nom_Barri,Codi_Districte,Nom_Districte,Latitud,Longitud,Data_Instalacio,Data_DesInstalacio,Font"
	maxRows  = 20000
)

var Adapter = snapshot.Adapter{Zone: "Europe/Madrid", Describe: describe, Read: read}
var resource = regexp.MustCompile(`^/data/dataset/` + catalog.EquipmentID + `/resource/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/download$`)
var catalogue = regexp.MustCompile(`^/[a-z]{2}/catalogo/[a-z0-9-]+$`)

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }

func describe(p snapshot.Pin, _ time.Time) (snapshot.Manifest, error) {
	if p.File != Filename {
		return snapshot.Manifest{}, fail("unsupported_edition", "expected a Barcelona noise equipment register")
	}
	m := snapshot.Manifest{
		Publisher: "Ajuntament de Barcelona", DatasetID: catalog.EquipmentID,
		FinalURL: "unknown", Rights: "Redistribution terms unverified. Local analysis only.",
		Member: Filename, Encoding: "UTF-8", Columns: Header, Excluded: &snapshot.Excluded{},
		Measurement: "Installation coordinates in decimal degrees (latitude, longitude). Local dates only, with no observation timestamps.",
		Parser:      "bcn-noise-equipment-csv/v1", Transform: Version,
		IndexSchema: "Installation ID and position intervals overlapping the selected month through capture day. Both endpoint dates included with uncertain times.",
	}
	if p.Synthetic {
		m.Publisher, m.DatasetID, m.DistributionID = "Synthetic fixture", "synthetic-equipment", "synthetic"
		m.FinalURL, m.Rights = "not applicable", "Generated test inputs only."
		p.URL, p.Catalogue = "", ""
	} else {
		u, err := url.Parse(p.URL)
		if err != nil || u.Scheme != "https" || u.Host != "opendata-ajuntament.barcelona.cat" || !resource.MatchString(u.Path) {
			return m, fail("unsupported_edition", "expected a municipal noise equipment distribution")
		}
		m.DistributionID = resource.FindStringSubmatch(u.Path)[1]
		p.URL = "https://" + u.Host + u.Path
		if p.Catalogue != "" {
			c, err := url.Parse(p.Catalogue)
			if err != nil || c.Scheme != "https" || c.Host != "datos.gob.es" || len(c.Path) > 1024 || !catalogue.MatchString(c.Path) {
				return m, fail("invalid_manifest", "unexpected catalogue reference")
			}
			p.Catalogue = "https://" + c.Host + c.Path
		}
	}
	m.Input = p
	return m, nil
}

type interval struct {
	Installed string  `json:"installed"`
	Removed   string  `json:"removed,omitempty"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
}

func (v interval) datesValid() bool {
	if _, err := time.Parse(time.DateOnly, v.Installed); err != nil {
		return false
	}
	if v.Removed == "" {
		return true
	}
	_, err := time.Parse(time.DateOnly, v.Removed)
	return err == nil && v.Installed <= v.Removed
}

func (v interval) plausible() bool {
	return v.Lat > 41 && v.Lat < 42 && v.Lon > 2 && v.Lon < 3
}

func (v interval) overlaps(first, last string) bool {
	return v.Installed <= last && (v.Removed == "" || v.Removed >= first)
}

func (v interval) before(next interval) bool {
	return v.Removed != "" && v.Removed < next.Installed
}

type Index struct {
	Installations map[string][]interval `json:"installations"`
	zone          *time.Location
	first, last   string
}

func (idx *Index) window(start, end time.Time, accessDate string) error {
	if _, err := time.Parse(time.DateOnly, accessDate); err != nil {
		return fail("invalid_manifest", "expected a register access date")
	}
	idx.zone = start.Location()
	idx.first = start.Format(time.DateOnly)
	idx.last = min(end.AddDate(0, 0, -1).Format(time.DateOnly), accessDate)
	if idx.first > idx.last {
		return fail("outside_coverage", "requested month follows the register capture")
	}
	return nil
}

func validID(id string) bool {
	return id != "" && id != "NA" && len(id) <= 64 && strings.IndexFunc(id, func(r rune) bool { return r < 32 }) < 0
}

func read(f *os.File, m *snapshot.Manifest, start, end time.Time) (any, error) {
	if m.Bytes > 4<<20 {
		return nil, fail("budget_exceeded", "noise equipment register too large")
	}
	m.CSVBytes = m.Bytes
	// Snapshot verification leaves the file positioned at EOF.
	return scan(io.NewSectionReader(f, 0, m.Bytes), m, start, end)
}

func scan(r io.Reader, m *snapshot.Manifest, start, end time.Time) (*Index, error) {
	idx := &Index{Installations: map[string][]interval{}}
	if err := idx.window(start, end, m.AccessDate); err != nil {
		return nil, err
	}

	// Bound physical lines before CSV decoding. Addresses may contain commas.
	lines := bufio.NewScanner(r)
	lines.Buffer(make([]byte, 16<<10), 16<<10)
	var src bytes.Reader
	dec := csv.NewReader(&src)
	dec.ReuseRecord = true
	dec.FieldsPerRecord = strings.Count(Header, ",") + 1
	line := 0
	for lines.Scan() {
		line++
		b := lines.Bytes()
		if line == 1 {
			b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
		}
		src.Reset(b)
		row, err := dec.Read()
		if err != nil || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return nil, fail("schema_changed", "invalid noise equipment CSV")
		}
		if line == 1 {
			if strings.Join(row, ",") != Header {
				return nil, fail("schema_changed", "unexpected noise equipment header")
			}
			continue
		}
		m.Clock.Total++
		if m.Clock.Total > maxRows {
			return nil, fail("budget_exceeded", "too many noise equipment rows")
		}
		id := strings.TrimSpace(row[0])
		if id == "" || id == "NA" {
			m.Excluded.Unkeyed++
			continue
		}
		v := interval{Installed: row[11], Removed: row[12]}
		if !validID(id) || !v.datesValid() {
			return nil, fail("schema_changed", "invalid installation ID or dates")
		}
		if !v.overlaps(idx.first, idx.last) {
			m.Excluded.OutsideMonth++
			continue
		}
		lat, latErr := strconv.ParseFloat(row[9], 64)
		lon, lonErr := strconv.ParseFloat(row[10], 64)
		v.Lat, v.Lon = lat, lon
		if latErr != nil || lonErr != nil || strings.ContainsAny(row[9]+row[10], "_xX") || !v.plausible() {
			m.Excluded.InvalidCoordinates++
			continue
		}
		idx.Installations[id] = append(idx.Installations[id], v)
		m.Counts.Rows++
	}
	if lines.Err() != nil {
		return nil, fail("unsupported_format", "noise equipment read or line limit failure")
	}
	if line == 0 {
		return nil, fail("schema_changed", "missing noise equipment header")
	}
	if len(idx.Installations) == 0 {
		return nil, fail("outside_coverage", "no usable installations for this month")
	}
	for id, rows := range idx.Installations {
		slices.SortFunc(rows, func(a, b interval) int { return cmp.Compare(a.Installed, b.Installed) })
		unique := slices.Compact(rows)
		m.Counts.DuplicateRows += len(rows) - len(unique)
		for i := 1; i < len(unique); i++ {
			if !unique[i-1].before(unique[i]) {
				return nil, fail("ambiguous_edition", "overlapping dates for one installation")
			}
		}
		idx.Installations[id] = unique
	}
	return idx, nil
}

func Decode(m snapshot.Manifest, b []byte) (*Index, error) {
	if m.Transform != Version || m.Timezone != Adapter.Zone {
		return nil, fail("unsupported_edition", "expected a Barcelona noise equipment snapshot")
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return nil, err
	}
	var idx Index
	if json.Unmarshal(b, &idx) != nil || len(idx.Installations) == 0 {
		return nil, fail("schema_changed", "invalid equipment index")
	}
	if err := idx.window(start, end, m.AccessDate); err != nil {
		return nil, err
	}
	n := 0
	for id, rows := range idx.Installations {
		if !validID(id) || len(rows) == 0 {
			return nil, fail("schema_changed", "invalid equipment ID or empty timeline")
		}
		n += len(rows)
		for i, v := range rows {
			if !v.datesValid() || !v.plausible() || !v.overlaps(idx.first, idx.last) || (i > 0 && !rows[i-1].before(v)) {
				return nil, fail("schema_changed", "invalid equipment timeline")
			}
		}
	}
	if n > maxRows || n != m.Counts.Rows-m.Counts.DuplicateRows {
		return nil, fail("schema_changed", "equipment index does not match source counts")
	}
	return &idx, nil
}

type Point struct {
	Lat, Lon float64
	Boundary bool
}

// At joins an observed installation ID to a date-compatible location.
// No start or removal hour was published. Boundary flags both endpoint
// dates, including readings on the removal day.
func (idx *Index) At(id string, at time.Time) (Point, bool) {
	day := at.In(idx.zone).Format(time.DateOnly)
	if day < idx.first || day > idx.last {
		return Point{}, false
	}
	rows := idx.Installations[id]
	i := sort.Search(len(rows), func(i int) bool { return rows[i].Installed > day }) - 1
	if i < 0 || (rows[i].Removed != "" && rows[i].Removed < day) {
		return Point{}, false
	}
	v := rows[i]
	return Point{Lat: v.Lat, Lon: v.Lon, Boundary: day == v.Installed || day == v.Removed}, true
}
