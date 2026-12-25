package places

import (
	"bytes"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	Version     = "bcn-places/v1"
	StreetsID   = "d7802fd1-cdfb-4562-9148-d18722d7e2d8"
	AddressesID = "25752522-3528-4c14-b68d-5f09a3e393bd"
	LandmarksID = "462e7ea8-aa84-4892-b93f-3bc9ab8e5b4b"
)

type edition struct {
	dataset, distribution, catalogue, header, encoding, kind string
}

var editions = map[string]edition{
	"carrerer.csv":                {StreetsID, "2b010e59-6952-4b27-9c4e-47fcaf64c916", "callejero-de-la-ciudad-de-barcelona", "codi_via,codi_carrer_ine,tipus_via,nom_curt,nom_oficial,nre_min,nre_max", "UTF-8", "street"},
	"llista_adreces_edificis.csv": {AddressesID, "661fe190-67c8-423a-b8eb-8140f547fde2", "listado-de-direcciones-de-edificios-de-la-ciudad-de-barcelona", "codi_carrer,nom_carrer,numpost_i,llepost_i,numpost_f,llepost_f,tipusnum,districte,nom_districte,barri,nom_barri,secc_est,secc_cens,codi_illa,solar,codi_parc,dist_post,x_etrs89,y_etrs89,longitud_wgs84,latitud_wgs84", "UTF-8", "address"},
	"opendatabcn_pics-csv.csv":    {LandmarksID, "31431b23-d5b9-42b8-bcd0-a84da9d8c7fa", "puntos-de-interes-turistico-dela-ciudad-de-barcelona", "register_id,name,institution_id,institution_name,created,modified,addresses_roadtype_id,addresses_roadtype_name,addresses_road_id,addresses_road_name,addresses_start_street_number,addresses_end_street_number,addresses_neighborhood_id,addresses_neighborhood_name,addresses_district_id,addresses_district_name,addresses_zip_code,addresses_town,addresses_main_address,addresses_type,values_id,values_attribute_id,values_category,values_attribute_name,values_value,values_outstanding,values_description,geo_epgs_25831_x,geo_epgs_25831_y,geo_epgs_4326_lat,geo_epgs_4326_lon,timetable", "UTF-16LE", "landmark"},
}

func Adapter(file string) (snapshot.Adapter, bool) {
	e, ok := editions[file]
	if !ok {
		return snapshot.Adapter{}, false
	}
	describe := func(pin snapshot.Pin, _ time.Time) (snapshot.Manifest, error) {
		url := "https://opendata-ajuntament.barcelona.cat/data/dataset/" + e.dataset + "/resource/" + e.distribution + "/download"
		catalogue := "https://datos.gob.es/es/catalogo/l01080193-" + e.catalogue
		if pin.File != file || !pin.Synthetic && (pin.URL != url || pin.Catalogue != "" && pin.Catalogue != catalogue) {
			return snapshot.Manifest{}, fail("unsupported_edition", "expected the registered place reference and URL")
		}
		pub, rights := "Ajuntament de Barcelona", "Local analysis only. Check publisher terms before redistribution."
		if pin.Synthetic {
			pin.URL, pin.Catalogue = "", ""
			pub, rights = "Synthetic fixture", "Generated fixture only."
		}
		return snapshot.Manifest{
			Publisher: pub, DatasetID: e.dataset, DistributionID: e.distribution, Input: pin, FinalURL: "unknown", Member: file,
			Encoding: e.encoding, Columns: e.header, Measurement: "Municipal " + e.kind + " directory. Historical applicability unverified.",
			Parser: "bcn-" + e.kind + "-csv/v1", Transform: Version, IndexSchema: "Rows and missing point counts. Search replays verified source bytes.", Rights: rights,
		}, nil
	}
	read := func(f *os.File, m *snapshot.Manifest, _, _ time.Time) (any, error) {
		if m.Bytes > 48<<20 {
			return nil, fail("budget_exceeded", "place reference exceeds 48 MiB")
		}
		raw, err := io.ReadAll(io.NewSectionReader(f, 0, m.Bytes))
		if err != nil || int64(len(raw)) != m.Bytes {
			return nil, fail("storage_error", "cannot read staged reference")
		}
		idx, err := e.scan(raw, nil)
		if err != nil {
			return nil, err
		}
		m.Clock.Total = idx.Rows
		m.Counts.Rows = idx.Rows
		m.CSVBytes = m.Bytes
		if idx.Unlocated > 0 {
			m.Excluded = &snapshot.Excluded{InvalidCoordinates: idx.Unlocated}
		}
		return idx, nil
	}
	return snapshot.Adapter{WholeFile: true, Describe: describe, Read: read}, true
}

type index struct {
	Rows      int `json:"rows"`
	Unlocated int `json:"unlocated"`
}

type record struct {
	row                            int
	id, name, district, start, end string
	lat, lon                       float64
}

func digits(s string, limit int) bool {
	return len(s) > 0 && len(s) <= limit && strings.Trim(s, "0123456789") == ""
}

func suffix(s string) bool {
	return s == "" || s == " " || (len(s) == 1 && s[0] >= 'A' && s[0] <= 'Z')
}

func number(s, letter string) string {
	n := strings.TrimLeft(strings.TrimSpace(s), "0")
	if n == "" {
		return ""
	}
	return n + strings.TrimSpace(letter)
}

func (r record) label() string {
	s := strings.TrimSpace(r.name + " " + r.start)
	if r.start != "" && r.end != "" && r.end != r.start {
		s += "-" + r.end
	}
	return s
}

func (e edition) scan(raw []byte, visit func(record)) (index, error) {
	var idx index
	bad := fail("schema_changed", "invalid municipal place reference")
	if e.encoding == "UTF-16LE" {
		if len(raw)%2 != 0 || !bytes.HasPrefix(raw, []byte{0xff, 0xfe}) {
			return idx, bad
		}
		units := make([]uint16, len(raw)/2-1)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(raw[2+2*i:])
		}
		raw = []byte(string(utf16.Decode(units)))
		if bytes.ContainsRune(raw, utf8.RuneError) {
			return idx, bad
		}
	}
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return idx, bad
	}
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})))
	reader.ReuseRecord = true
	cols, err := reader.Read()
	if err != nil || len(cols) != strings.Count(e.header, ",")+1 || strings.Join(cols, ",") != e.header {
		return idx, bad
	}
	seen := map[string]bool{}
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return idx, bad
		}
		idx.Rows++
		if idx.Rows > 500000 {
			return idx, fail("budget_exceeded", "too many reference rows")
		}
		r := record{row: idx.Rows, id: strings.TrimPrefix(row[0], "\ufeff")}
		if !digits(r.id, 32) {
			return idx, bad
		}
		if e.dataset != AddressesID {
			if seen[r.id] {
				return idx, bad
			}
			seen[r.id] = true
		}
		var x, y string
		switch e.dataset {
		case StreetsID:
			r.name = row[4]
		case AddressesID:
			if !digits(row[2], 5) || (row[4] != "" && !digits(row[4], 5)) || !suffix(row[3]) || !suffix(row[5]) {
				return idx, bad
			}
			r.name, r.start, r.end, r.district = row[1], number(row[2], row[3]), number(row[4], row[5]), row[7]
			x, y = row[19], row[20]
		case LandmarksID:
			r.name, r.district = row[1], row[14]
			x, y = row[30], row[29]
		}
		if len(r.name) > 1024 || len(r.start) > 16 || len(r.end) > 16 || (r.name == "" && e.dataset != AddressesID) {
			return idx, bad
		}
		if e.dataset != StreetsID {
			if !districtCode(r.district) {
				return idx, bad
			}
			lon, a := strconv.ParseFloat(x, 64)
			lat, b := strconv.ParseFloat(y, 64)
			if a != nil || b != nil || !(lon >= 2 && lon <= 3 && lat >= 41 && lat <= 42) {
				idx.Unlocated++
			} else {
				r.lat, r.lon = lat, lon
			}
		}
		if visit != nil {
			visit(r)
		}
	}
	if idx.Rows == 0 {
		return idx, bad
	}
	return idx, nil
}

func districtCode(s string) bool {
	return len(s) == 2 && (s == "10" || s[0] == '0' && s[1] >= '1' && s[1] <= '9')
}

func replay(m snapshot.Manifest, b, raw []byte, visit func(record)) error {
	var expect index
	e, ok := editions[m.Input.File]
	bad := fail("schema_changed", "invalid place index")
	if !ok || m.Transform != Version || m.DatasetID != e.dataset || m.Columns != e.header || json.Unmarshal(b, &expect) != nil || expect.Rows != m.Counts.Rows {
		return bad
	}
	got, err := e.scan(raw, visit)
	if err == nil && got != expect {
		return bad
	}
	return err
}
