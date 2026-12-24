// Package window is the complete data surface of the isolated reader.
// It has no dependency on the operator's stores, identifiers or adapters.
package window

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const Schema = "window/v1"
const BlockHours = 24
const Width = 48 // Two channels, 24 bytes each. Little endian.
const MaxLimit = 96

var Err = errors.New("window unavailable or invalid request")
var opaque = regexp.MustCompile("^[a-f0-9]{24}$")
var digest = regexp.MustCompile("^[a-f0-9]{64}$")

type Cell struct {
	ID string `json:"area_id"`
	X  int    `json:"x_m"`
	Y  int    `json:"y_m"`
}
type Tick struct {
	ID      string `json:"hour_id"`
	Weekday int    `json:"weekday"`
	Hour    int    `json:"local_hour"`
	Fold    int    `json:"fold"`
}
type Index struct {
	Schema string   `json:"schema"`
	Cells  []Cell   `json:"areas"`
	Times  []Tick   `json:"hours"`
	Blocks []string `json:"blocks"`
}
type Reader struct {
	root      string
	idx       Index
	positions map[string]int
	cache     [][]byte
}

func Hash(b []byte) string  { d := sha256.Sum256(b); return hex.EncodeToString(d[:]) }
func Filename(n int) string { return fmt.Sprintf("%04d.bin.gz", n) }
func load(path, id string, maxBytes int64) ([]byte, error) {
	s, e := os.Lstat(path)
	if e != nil || !s.Mode().IsRegular() || s.Size() < 1 || s.Size() > maxBytes {
		return nil, Err
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, Err
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if e != nil || int64(len(b)) != s.Size() || Hash(b) != id {
		return nil, Err
	}
	return b, nil
}
func Open(root, pin string) (*Reader, error) {
	if !digest.MatchString(pin) {
		return nil, Err
	}
	b, e := load(filepath.Join(root, "index.json"), pin, 4<<20)
	if e != nil {
		return nil, Err
	}
	var i Index
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&i) != nil || dec.Decode(new(any)) != io.EOF || i.Schema != Schema || len(i.Cells) < 1 || len(i.Cells) > 4000 || len(i.Times) < 1 || len(i.Times) > 18000 || len(i.Blocks) != (len(i.Times)+BlockHours-1)/BlockHours {
		return nil, Err
	}
	entries, e := os.ReadDir(root)
	if e != nil || len(entries) != 1+len(i.Blocks) {
		return nil, Err
	}
	for k, h := range i.Blocks {
		if !digest.MatchString(h) || entries[k].Name() != Filename(k) || !entries[k].Type().IsRegular() {
			return nil, Err
		}
	}
	pos := make(map[string]int, len(i.Cells))
	for k, c := range i.Cells {
		_, dup := pos[c.ID]
		if !opaque.MatchString(c.ID) || dup || c.X < -100000 || c.X > 100000 || c.Y < -100000 || c.Y > 100000 {
			return nil, Err
		}
		pos[c.ID] = k
	}
	seen := map[string]bool{}
	for _, t := range i.Times {
		if !opaque.MatchString(t.ID) || seen[t.ID] || t.Weekday < 1 || t.Weekday > 7 || t.Hour < 0 || t.Hour > 23 || t.Fold < 0 || t.Fold > 1 {
			return nil, Err
		}
		seen[t.ID] = true
	}
	return &Reader{root: root, idx: i, positions: pos}, nil
}

var reasons = []string{"", "incomplete_equipment_register", "missing_equipment_register", "unlocated_noise_reports", "equipment_date_boundary", "missing_noise_archive", "incomplete_bicing_roster", "missing_bicing_pair"}
var flags = []string{"no_reports", "no_usable_measurement", "unlocated", "date_boundary", "duplicate_minutes", "conflicting_minutes", "insufficient_minutes", "ambiguous_metadata", "moved", "capacity_changed", "no_metadata", "invalid_coordinates", "invalid_capacity", "conflicting_update", "offline", "unusable_report_time", "no_asof_metadata", "invalid_stock", "outage", "conflicting_report", "activity_unknown", "insufficient_span"}

func ReasonCode(reason string) (uint16, error) {
	for i, s := range reasons {
		if s == reason {
			return uint16(i), nil
		}
	}
	return 0, Err
}

var maskBits = func() map[string]uint32 {
	m := map[string]uint32{}
	for i, s := range flags {
		m[s] = 1 << i
	}
	return m
}()

func Bits(s string) (uint32, error) {
	var mask uint32
	for s != "" {
		var f string
		f, s, _ = strings.Cut(s, "|")
		b := maskBits[f]
		if b == 0 {
			return 0, Err
		}
		mask |= b
	}
	return mask, nil
}

type Measure struct {
	Reporting uint16   `json:"reporting"`
	Fresh     uint16   `json:"fresh"`
	Usable    uint16   `json:"usable"`
	Active    uint16   `json:"known_active"`
	Eligible  *uint16  `json:"eligible"`
	Reason    string   `json:"unknown_reason"`
	Flags     []string `json:"flags"`
	Value     *float64 `json:"value"`
}

func decode(b []byte) (Measure, error) {
	u := binary.LittleEndian.Uint16
	code := u(b[10:])
	mask := binary.LittleEndian.Uint32(b[12:])
	value := math.Float64frombits(binary.LittleEndian.Uint64(b[16:]))
	m := Measure{Reporting: u(b), Fresh: u(b[2:]), Usable: u(b[4:]), Active: u(b[6:]), Flags: []string{}}
	if int(code) >= len(reasons) || mask>>len(flags) != 0 || math.IsNaN(value) || math.IsInf(value, 0) || m.Usable > m.Fresh || m.Fresh > m.Reporting || m.Usable > m.Active || m.Usable == 0 && value != 0 {
		return Measure{}, Err
	}
	if code == 0 {
		v := u(b[8:])
		m.Eligible = &v
	} else {
		m.Reason = reasons[code]
	}
	if m.Usable > 0 {
		m.Value = &value
	}
	for k, f := range flags {
		if mask&(1<<k) != 0 {
			m.Flags = append(m.Flags, f)
		}
	}
	return m, nil
}

// Pinned returns a new immutable in-memory reader for a bounded rehearsal.
// Load and hash every block before returning anything. Open still returns
// a streaming reader which rechecks the requested files on each call.
func (r *Reader) Pinned() (*Reader, error) {
	if len(r.idx.Cells)*len(r.idx.Times) > 2000000 {
		return nil, Err
	}
	c := *r
	c.cache = make([][]byte, len(r.idx.Blocks))
	for n := range c.cache {
		b, e := r.block(n)
		if e != nil {
			return nil, e
		}
		c.cache[n] = b
	}
	return &c, nil
}
func (r *Reader) block(n int) ([]byte, error) {
	if r.cache != nil {
		return r.cache[n], nil
	}
	size := Width * len(r.idx.Cells) * min(BlockHours, len(r.idx.Times)-n*BlockHours)
	b, e := load(filepath.Join(r.root, Filename(n)), r.idx.Blocks[n], int64(size+65536))
	if e != nil {
		return nil, Err
	}
	z, e := gzip.NewReader(bytes.NewReader(b))
	if e != nil {
		return nil, Err
	}
	defer z.Close()
	buf, e := io.ReadAll(io.LimitReader(z, int64(size)+1))
	if e != nil || len(buf) != size {
		return nil, Err
	}
	return buf, nil
}

// Verify decodes every record, including blank measurements.
func (r *Reader) Verify() (int, int, error) {
	total, both := 0, 0
	for n := range r.idx.Blocks {
		buf, e := r.block(n)
		if e != nil {
			return 0, 0, e
		}
		for len(buf) > 0 {
			a, e := decode(buf)
			if e != nil {
				return 0, 0, e
			}
			b, e := decode(buf[Width/2:])
			if e != nil {
				return 0, 0, e
			}
			if a.Value != nil && b.Value != nil {
				both++
			}
			total++
			buf = buf[Width:]
		}
	}
	return total, both, nil
}

type Page struct {
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}
type Query struct {
	Area  string `json:"area_id"`
	Start int    `json:"start"`
	Limit int    `json:"limit"`
}
type Areas struct {
	Hours int    `json:"hours"`
	Count int    `json:"areas"`
	Cells []Cell `json:"cells"`
	Next  *int   `json:"next_offset,omitempty"`
}
type Row struct {
	Tick
	Relative int     `json:"relative_hour"`
	Noise    Measure `json:"noise_db"`
	Bikes    Measure `json:"bike_fraction_change"`
}
type Results struct {
	Area string `json:"area_id"`
	Rows []Row  `json:"rows"`
	Next *int   `json:"next_start,omitempty"`
}

func bounds(n, start, limit int) (int, *int, error) {
	if start < 0 || start >= n || limit < 1 || limit > MaxLimit {
		return 0, nil, Err
	}
	if start+limit >= n {
		return n, nil, nil
	}
	end := start + limit
	return end, &end, nil
}
func (r *Reader) List(q Page) (Areas, error) {
	end, next, e := bounds(len(r.idx.Cells), q.Offset, q.Limit)
	if e != nil {
		return Areas{}, Err
	}
	return Areas{len(r.idx.Times), len(r.idx.Cells), r.idx.Cells[q.Offset:end], next}, nil
}
func (r *Reader) Read(q Query) (Results, error) {
	k, ok := r.positions[q.Area]
	end, next, e := bounds(len(r.idx.Times), q.Start, q.Limit)
	if !ok || e != nil {
		return Results{}, Err
	}
	res := Results{Area: q.Area, Next: next}
	var data []byte
	for i := q.Start; i < end; i++ {
		if data == nil || i%BlockHours == 0 {
			data, e = r.block(i / BlockHours)
			if e != nil {
				return Results{}, Err
			}
		}
		off := (i%BlockHours*len(r.idx.Cells) + k) * Width
		a, e := decode(data[off:])
		if e != nil {
			return Results{}, Err
		}
		b, e := decode(data[off+Width/2:])
		if e != nil {
			return Results{}, Err
		}
		res.Rows = append(res.Rows, Row{r.idx.Times[i], i, a, b})
	}
	return res, nil
}
