package research

import (
	"bufio"
	"compress/gzip"
	"encoding/csv"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A normalized panel avoids copying readings into every overlapping area.
// A (sensor, hour) references a site. Each site has zero or more cell links.
var headings = map[string]string{
	"panel":   "area_id,hour_id,ordinal,weekday,local_hour,fold,noise_reporting,noise_fresh,noise_usable,noise_known_active,noise_eligible,noise_unknown_reason,noise_median_db,noise_flags,bicing_reporting,bicing_fresh,bicing_usable,bicing_known_active,bicing_eligible,bicing_unknown_reason,bicing_median_fraction_change,bicing_flags",
	"sensors": "hour_id,channel,sensor_id,site_id,eligible,reports,fresh,value,unit,capacity,span_seconds,flags",
	"links":   "site_id,area_id,distance_m",
	"private": "kind,opaque_id,source_id,utc,local,east_m,north_m,latitude,longitude",
}
var kinds = []string{"panel", "sensors", "links", "private"}

func tableName(seq int, kind string) string { return fmt.Sprintf("%02d-%s.csv.gz", seq, kind) }

type File struct {
	Kind  string `json:"kind"`
	SHA   string `json:"sha256"`
	Bytes int64  `json:"bytes"`
	Rows  int    `json:"rows"`
}
type table struct {
	file  *os.File
	buf   *bufio.Writer
	zip   *gzip.Writer
	csv   *csv.Writer
	count int
	err   error
}

func createTable(dir string, seq int, kind string) (*table, error) {
	f, err := os.OpenFile(filepath.Join(dir, tableName(seq, kind)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	b := bufio.NewWriterSize(f, 1<<18)
	z, _ := gzip.NewWriterLevel(b, gzip.BestSpeed)
	w := csv.NewWriter(z)
	t := &table{file: f, buf: b, zip: z, csv: w}
	t.err = w.Write(strings.Split(headings[kind], ","))
	return t, nil
}
func (t *table) push(fields []string) {
	if t.err == nil {
		t.err = t.csv.Write(fields)
		t.count++
	}
}
func (t *table) finish(kind string) (File, error) {
	t.csv.Flush()
	for _, err := range []error{t.err, t.csv.Error(), t.zip.Close(), t.buf.Flush(), t.file.Sync(), t.file.Close()} {
		if err != nil {
			return File{}, err
		}
	}
	digest, size, err := fileHash(t.file.Name(), maxTable)
	if err != nil {
		return File{}, err
	}
	return File{kind, digest, size, t.count}, os.Chmod(t.file.Name(), 0400)
}

func number(n int) string      { return strconv.Itoa(n) }
func decimal(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
func optional(n int) string {
	if n <= 0 {
		return ""
	}
	return number(n)
}
func boolean(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

type bucket struct {
	reports, fresh, active int
	flags                  []string
	values                 []float64
}

func (b *bucket) reset() {
	b.reports, b.fresh, b.active = 0, 0, 0
	b.flags = b.flags[:0]
	b.values = b.values[:0]
}
func (b *bucket) add(r Reading) {
	if r.Reports > 0 {
		b.reports++
	}
	if r.Fresh > 0 {
		b.fresh++
	}
	if r.Eligible {
		b.active++
	}
	if r.Value != nil {
		b.values = append(b.values, *r.Value)
	}
	for _, flag := range r.Flags {
		if !slices.Contains(b.flags, flag) {
			b.flags = append(b.flags, flag)
		}
	}
}
func (b *bucket) columns(dst []string, reason string) {
	dst[0], dst[1], dst[2], dst[3] = number(b.reports), number(b.fresh), number(len(b.values)), number(b.active)
	if reason == "" && slices.Contains(b.flags, "date_boundary") {
		reason = "equipment_date_boundary"
	}
	dst[4], dst[5] = dst[3], reason
	if reason != "" {
		dst[4] = ""
	}
	if n := len(b.values); n > 0 {
		slices.Sort(b.values)
		lo, hi := b.values[(n-1)/2], b.values[n/2]
		if math.Abs(lo) > math.MaxFloat64/2 || math.Abs(hi) > math.MaxFloat64/2 {
			dst[6] = decimal(lo/2 + hi/2)
		} else {
			dst[6] = decimal((lo + hi) / 2)
		}
	} else {
		dst[6] = ""
		if b.reports == 0 {
			if !slices.Contains(b.flags, "no_reports") {
				b.flags = append(b.flags, "no_reports")
			}
		} else {
			b.flags = append(b.flags, "no_usable_measurement")
		}
	}
	dst[7] = strings.Join(b.flags, "|")
}

type site struct {
	token string
	links []link
}
type xy struct{ lat, lon float64 }
type assembler struct {
	period  string
	grid    grid
	key     []byte
	tables  map[string]*table
	cells   [][2]bucket
	sensors map[string]string
	sites   map[xy]site
}

func (a *assembler) location(r Reading) site {
	if r.Lat == 0 || r.Lon == 0 {
		return site{}
	}
	p := xy{r.Lat, r.Lon}
	if v, ok := a.sites[p]; ok {
		return v
	}
	x, y := project(p.lat, p.lon)
	s := site{opaque(a.key, "site/"+a.period, decimal(p.lat)+","+decimal(p.lon)), a.grid.nearby(x, y)}
	a.tables["private"].push([]string{"site", s.token, "", "", "", decimal(x), decimal(y), decimal(p.lat), decimal(p.lon)})
	for _, l := range s.links {
		a.tables["links"].push([]string{s.token, a.grid.IDs[l.index], strconv.FormatFloat(l.distance, 'f', 3, 64)})
	}
	a.sites[p] = s
	return s
}
func (a *assembler) reading(channel int, at string, r Reading) error {
	label, unit := "noise", "dB"
	if channel == 1 {
		label, unit = "bicing", "fraction"
	}
	id := label + "/" + r.ID
	token := a.sensors[id]
	if token == "" {
		token = opaque(a.key, "sensor", id)
		a.tables["private"].push([]string{label, token, r.ID, "", "", "", "", "", ""})
		a.sensors[id] = token
	}
	if len(a.sites) > 50000 || len(a.sensors) > 8192 {
		return problem("budget_exceeded", "too many monthly sensor sites")
	}
	s := a.location(r)
	for _, l := range s.links {
		a.cells[l.index][channel].add(r)
	}
	value, span := "", ""
	if r.Value != nil {
		if !r.Eligible || s.token == "" {
			return mismatch()
		}
		value = decimal(*r.Value)
	}
	if r.FirstUnix > 0 {
		span = strconv.FormatInt(r.LastUnix-r.FirstUnix, 10)
	}
	a.tables["sensors"].push([]string{at, label, token, s.token, boolean(r.Eligible), number(r.Reports), number(r.Fresh), value, unit, optional(r.Capacity), span, strings.Join(r.Flags, "|")})
	return nil
}
func (a *assembler) hour(m *MonthStats, at time.Time, ordinal int, f frame) error {
	instant := at.UTC().Format(time.RFC3339)
	token := opaque(a.key, "hour", instant)
	a.tables["private"].push([]string{"hour", token, "", instant, at.Format(time.RFC3339), "", "", "", ""})
	for i := range a.cells {
		a.cells[i][0].reset()
		a.cells[i][1].reset()
	}
	var observed, usable [2]bool
	for k, list := range [2][]Reading{f.Noise, f.Bikes} {
		stats := &m.Noise
		if k == 1 {
			stats = &m.Bicing
		}
		prev := ""
		for _, r := range list {
			if r.ID == "" || r.ID <= prev {
				return mismatch()
			}
			prev = r.ID
			if err := a.reading(k, token, r); err != nil {
				return err
			}
			if r.Reports > 0 {
				observed[k] = true
			}
			if r.Value != nil {
				stats.UsableIDHours++
				usable[k] = true
			}
			if !r.Eligible {
				continue
			}
			stats.KnownActiveIDHours++
		}
		if usable[k] {
			stats.UsableHours++
		}
		if !observed[k] {
			stats.addGap(at)
		}
	}
	if observed[0] && observed[1] {
		m.BothHours++
	}
	if usable[0] && usable[1] {
		m.BothUsableHours++
	}
	row := [22]string{"", token, number(ordinal), number((int(at.Weekday())+6)%7 + 1), number(at.Hour()), boolean(at.Add(-time.Hour).Hour() == at.Hour())}
	for i, id := range a.grid.IDs {
		row[0] = id
		pair := &a.cells[i]
		pair[0].columns(row[6:14], m.Noise.UnknownReason)
		pair[1].columns(row[14:], m.Bicing.UnknownReason)
		if pair[0].reports > 0 && pair[1].reports > 0 {
			m.BothCellHours++
		}
		if len(pair[0].values) > 0 && len(pair[1].values) > 0 {
			m.BothUsableCellHours++
		}
		if pair[0].reports == 0 && pair[1].reports == 0 {
			m.EmptyCellHours++
		}
		a.tables["panel"].push(row[:])
	}
	for _, t := range a.tables {
		if t.err != nil {
			return t.err
		}
	}
	return nil
}
