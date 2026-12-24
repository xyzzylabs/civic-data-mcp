package flows

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	tripHeader  = "fecha|periodo|origen|destino|distancia|actividad_origen|actividad_destino|estudio_origen_posible|estudio_destino_posible|residencia|renta|edad|sexo|viajes|viajes_km"
	crossHeader = "seccion_ine|distrito_ine|municipio_ine|distrito_mitma|municipio_mitma|gau_mitma"
	maxRows     = 40_000_000
	maxZones    = 32
)

type Zone struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	District     string `json:"district_ine"`
	Municipality string `json:"municipality_mitma"`
	GAU          string `json:"gau_mitma"`
	Sections     int    `json:"census_sections"`
	Discarded    bool   `json:"discarded"`
}
type Audit struct {
	CompleteRows int `json:"complete_source_rows"`
	TailBytes    int `json:"ignored_unterminated_bytes"`
	Inside       int `json:"internal_rows"`
	Withheld     int `json:"internal_rows_with_na_age_or_sex"`
	Discarded    int `json:"discarded_districts_in_quality_file"`
}
type index struct {
	Transform string   `json:"transform"`
	Inputs    Manifest `json:"inputs"`
	Audit     Audit    `json:"audit"`
	Zones     []Zone   `json:"zones"`
	Cells     []Cell   `json:"cells"`
}

func table(dir, name, header string, process func([]string) error) error {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.Comma = '|'
	r.ReuseRecord = true
	cols, err := r.Read()
	if err != nil || !slices.Equal(cols, strings.Split(header, "|")) {
		return fmt.Errorf("%s: unexpected columns", name)
	}
	for n := 2; ; n++ {
		row, err := r.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: invalid row %d", name, n)
		}
		if err = process(row); err != nil {
			return fmt.Errorf("%s row %d: %w", name, n, err)
		}
	}
}

var zoneID = regexp.MustCompile(`^[0-9]{5,12}(_AM)?$`)
var districtID = regexp.MustCompile(`^[0-9]{7}$`)
var sectionID = regexp.MustCompile(`^[0-9]{10}$`)

// Limit the first adapter to unambiguous, wholly contained districts.
// No area interpolation, clipping or allocation to smaller geometries.
func (idx *index) geography(dir string) error {
	m := idx.Inputs
	zones := map[string]*Zone{}
	others := map[string]bool{}
	sections := map[string]bool{}
	districts := map[string]string{}
	err := table(dir, "crosswalk.csv", crossHeader, func(s []string) error {
		id := s[3]
		if s[2] != m.Municipality {
			others[id] = true
			return nil
		}
		if !sectionID.MatchString(s[0]) || !districtID.MatchString(s[1]) || !strings.HasPrefix(s[0], s[1]) || !strings.HasPrefix(s[1], s[2]) || !zoneID.MatchString(id) || !zoneID.MatchString(s[4]) || s[5] == "" || len(s[5]) > 128 || !utf8.ValidString(s[5]) || sections[s[0]] {
			return errors.New("invalid or duplicate census section")
		}
		sections[s[0]] = true
		if old, ok := districts[s[1]]; ok && old != id {
			return errors.New("split INE district")
		}
		districts[s[1]] = id
		z := zones[id]
		if z == nil {
			z = &Zone{ID: id, District: s[1], Municipality: s[4], GAU: s[5]}
			zones[id] = z
		}
		if z.District != s[1] || z.Municipality != s[4] || z.GAU != s[5] {
			return errors.New("ambiguous MITMS district")
		}
		z.Sections++
		return nil
	})
	if err != nil {
		return err
	}
	if len(zones) == 0 || len(zones) > maxZones {
		return errors.New("expected 1 to 32 districts")
	}
	err = table(dir, "names.csv", "ID|name", func(s []string) error {
		if z := zones[s[0]]; z != nil {
			if z.Name != "" || len(s[1]) > 160 || strings.TrimSpace(s[1]) == "" || !utf8.ValidString(s[1]) {
				return errors.New("invalid district label")
			}
			z.Name = s[1]
		}
		return nil
	})
	if err != nil {
		return err
	}
	excluded := map[string]bool{}
	err = table(dir, "discarded.csv", "fecha|zona", func(s []string) error {
		if s[0] != m.day() || s[1] == "" || excluded[s[1]] {
			return errors.New("invalid or repeated daily exclusion")
		}
		excluded[s[1]] = true
		return nil
	})
	if err != nil {
		return err
	}
	idx.Audit.Discarded = len(excluded)
	for id, z := range zones {
		if z.Name == "" || others[id] {
			return errors.New("unnamed or cross-municipality district")
		}
		z.Discarded = excluded[id]
		idx.Zones = append(idx.Zones, *z)
	}
	slices.SortFunc(idx.Zones, func(a, b Zone) int { return strings.Compare(a.ID, b.ID) })
	return nil
}

// Exact thousandths. At most eight integral digits times maxRows fits int64.
func milli(b []byte) (int64, bool) {
	whole, frac, dot := bytes.Cut(b, []byte("."))
	if len(whole) < 1 || len(whole) > 8 || len(frac) > 3 || dot && len(frac) == 0 {
		return 0, false
	}
	var n int64
	for _, part := range [][]byte{whole, frac} {
		for _, c := range part {
			if c < '0' || c > '9' {
				return 0, false
			}
			n = n*10 + int64(c-'0')
		}
	}
	for i := len(frac); i < 3; i++ {
		n *= 10
	}
	return n, true
}

type sums struct {
	count     int
	trips, km int64
}

func build(ctx context.Context, dir string, m Manifest) (index, error) {
	idx := index{Inputs: m, Transform: transform}
	if err := idx.geography(dir); err != nil {
		return index{}, err
	}
	f, err := os.Open(filepath.Join(dir, m.files()[0].name))
	if err != nil {
		return index{}, err
	}
	defer f.Close()
	zip, err := gzip.NewReader(f)
	if err != nil {
		return index{}, err
	}
	defer zip.Close()
	stream := &io.LimitedReader{R: zip, N: (4 << 30) + 1}
	r := bufio.NewReaderSize(stream, 4096)
	zones := map[string]int{}
	n := len(idx.Zones)
	for i, z := range idx.Zones {
		zones[z.ID] = i
	}
	totals := make([]sums, 24*n*n)
	day := m.day()
	for row := 0; ; row++ {
		if row%4096 == 0 && ctx.Err() != nil {
			return index{}, ctx.Err()
		}
		line, e := r.ReadSlice('\n')
		if e != nil {
			if m.partial() && e == io.ErrUnexpectedEOF {
				idx.Audit.TailBytes = len(line)
				break
			}
			if m.partial() || e != io.EOF {
				return index{}, errors.New("invalid, oversized or unexpectedly terminated gzip stream")
			}
			if len(line) == 0 {
				break
			}
		}
		line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
		if row == 0 {
			if string(line) != tripHeader {
				return index{}, errors.New("unexpected trip schema")
			}
			continue
		}
		if row > maxRows {
			return index{}, errors.New("trip row budget exceeded")
		}
		var fields [15][]byte
		for i := range fields {
			value, rest, sep := bytes.Cut(line, []byte("|"))
			if sep != (i < 14) || len(value) == 0 {
				return index{}, fmt.Errorf("invalid trip fields at row %d", row)
			}
			fields[i], line = value, rest
		}
		for _, id := range fields[2:4] {
			if len(id) > 40 || len(bytes.TrimSpace(id)) != len(id) || bytes.ContainsAny(id, "\t\r\n\x00") {
				return index{}, fmt.Errorf("invalid endpoint at row %d", row)
			}
		}
		p := fields[1]
		if string(fields[0]) != day || len(p) != 2 || p[0] < '0' || p[0] > '2' || p[1] < '0' || p[1] > '9' || p[0] == '2' && p[1] > '3' {
			return index{}, fmt.Errorf("invalid departure date or hour at row %d", row)
		}
		trips, ok := milli(fields[13])
		km, valid := milli(fields[14])
		if !ok || !valid {
			return index{}, fmt.Errorf("invalid trip measures at row %d", row)
		}
		idx.Audit.CompleteRows++
		o, in := zones[string(fields[2])]
		d, out := zones[string(fields[3])]
		if !in || !out {
			continue
		}
		if idx.Zones[o].Discarded || idx.Zones[d].Discarded {
			return index{}, errors.New("flow contradicts district exclusion")
		}
		idx.Audit.Inside++
		if string(fields[11]) == "NA" || string(fields[12]) == "NA" {
			idx.Audit.Withheld++
		}
		h := 10*int(p[0]-'0') + int(p[1]-'0')
		s := &totals[(h*n+o)*n+d]
		s.count++
		s.trips += trips
		s.km += km
	}
	if stream.N == 0 {
		return index{}, errors.New("decompression budget exceeded")
	}
	if idx.Audit.CompleteRows == 0 {
		return index{}, errors.New("no complete trip records")
	}
	for i, v := range totals {
		o, d := idx.Zones[(i/n)%n], idx.Zones[i%n]
		c := Cell{Period: fmt.Sprintf("%02d", i/(n*n)), Origin: o.ID, Destination: d.ID, Rows: v.count}
		switch {
		case o.Discarded || d.Discarded:
			c.Status = "excluded_zone"
		case v.count == 0 && m.partial():
			c.Status = "absent_in_prefix"
		case v.count == 0:
			c.Status = "unreported"
		default:
			c.Status = "reported"
			if m.partial() {
				c.Status = "partial"
			}
			c.Trips = decimal(v.trips)
			c.KM = decimal(v.km)
		}
		idx.Cells = append(idx.Cells, c)
	}
	return idx, nil
}
func decimal(x int64) string { return fmt.Sprintf("%d.%03d", x/1000, x%1000) }
