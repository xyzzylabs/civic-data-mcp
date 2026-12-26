// Package clockaudit checks explicit clock pairs. It does not repair input
// timestamps or infer a roster, time zone or observation cadence.
package clockaudit

import (
	"bufio"
	"cmp"
	"crypto/sha256"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // Offline fallback when the OS has no zone database.
	"unicode/utf8"
)

const (
	maxBytes    = 16 << 20
	maxRows     = 100_000
	maxLine     = 4096
	header      = "id,snapshot_utc,snapshot_local,device_utc,value"
	civilLayout = "2006-01-02T15:04:05"
	utcLayout   = civilLayout + "Z"
)

type Config struct {
	Zone     string `json:"zone"`
	Cadence  int64  `json:"cadence_seconds"`
	MaxDelay int64  `json:"max_delay_seconds"`
}

type Report struct {
	Schema      string           `json:"schema"`
	Config      Config           `json:"config"`
	InputSHA256 string           `json:"input_sha256"`
	Rows        int              `json:"rows"`
	Pairs       Pairs            `json:"pairs"`
	Device      Device           `json:"device"`
	Timeline    Timeline         `json:"timeline"`
	Examples    map[string][]int `json:"example_records"`
}

type Pairs struct {
	Matched          int `json:"matched"`
	Mismatched       int `json:"mismatched"`
	Uncheckable      int `json:"uncheckable"`
	MissingUTC       int `json:"missing_utc"`
	InvalidUTC       int `json:"invalid_utc"`
	MissingLocal     int `json:"missing_local"`
	InvalidLocal     int `json:"invalid_local"`
	Nonexistent      int `json:"nonexistent_local"`
	Ambiguous        int `json:"ambiguous_local"`
	AmbiguousMatched int `json:"ambiguous_matched"`
}

type Device struct {
	Missing     int    `json:"missing"`
	Invalid     int    `json:"invalid"`
	Uncheckable int    `json:"uncheckable"`
	Future      int    `json:"future"`
	WithinLimit int    `json:"within_limit"`
	Delayed     int    `json:"delayed"`
	MaxObserved *int64 `json:"max_observed_delay_seconds"`
}

type Timeline struct {
	IDs           int   `json:"ids_with_utc"`
	Keys          int   `json:"distinct_keys"`
	DuplicateRows int   `json:"duplicate_rows"`
	ConflictKeys  int   `json:"conflict_keys"`
	GapIntervals  int   `json:"gap_intervals"`
	MissingSlots  int64 `json:"missing_slots"`
	Irregular     int   `json:"irregular_intervals"`
}

func (r *Report) example(reason string, record int) {
	if len(r.Examples[reason]) < 3 {
		r.Examples[reason] = append(r.Examples[reason], record)
	}
}

var zoneName = regexp.MustCompile(`^(UTC|[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+)+)$`)

func (c Config) location() (*time.Location, error) {
	if c.Cadence <= 0 || c.MaxDelay < 0 {
		return nil, errors.New("require positive cadence and nonnegative maximum delay in seconds")
	}
	if len(c.Zone) > 128 || !zoneName.MatchString(c.Zone) || strings.HasPrefix(c.Zone, "right/") || strings.HasPrefix(c.Zone, "posix/") {
		return nil, errors.New("supply UTC or a named IANA zone such as Europe/Madrid")
	}
	loc, err := time.LoadLocation(c.Zone)
	if err != nil {
		return nil, errors.New("unknown or unavailable IANA zone")
	}
	return loc, nil
}

func parse(s, layout string) (time.Time, bool) {
	if len(s) != len(layout) {
		return time.Time{}, false
	}
	t, err := time.Parse(layout, s)
	return t, err == nil && t.Year() > 0 && t.Format(layout) == s
}

// A civil label is represented here as a UTC-shaped tuple for arithmetic only.
// Validate both sides of adjacent transitions by round trip. Never accept the
// implicit choice of a fold made by time.Date, or assume a one-hour change.
func localKind(wall time.Time, loc *time.Location) (exists, ambiguous bool) {
	y, m, d := wall.Date()
	h, min, sec := wall.Clock()
	t := time.Date(y, m, d, h, min, sec, 0, loc)
	_, offset := t.Zone()
	if t.Unix()+int64(offset) != wall.Unix() {
		return false, false
	}
	start, end := t.ZoneBounds()
	for _, boundary := range []time.Time{start.Add(-time.Second), end} {
		_, other := boundary.In(loc).Zone()
		if offset == other {
			continue
		}
		alternative := time.Unix(wall.Unix()-int64(other), 0).In(loc)
		if _, actual := alternative.Zone(); actual == other {
			return true, true
		}
	}
	return true, false
}

func (r *Report) pair(utc, local string, loc *time.Location) (time.Time, bool) {
	p := &r.Pairs
	at, ok := parse(utc, utcLayout)
	if utc == "" {
		p.MissingUTC++
		r.example("missing_utc", r.Rows)
	} else if !ok {
		p.InvalidUTC++
		r.example("invalid_utc", r.Rows)
	}
	wall, valid := parse(local, civilLayout)
	var exists, ambiguous bool
	if local == "" {
		p.MissingLocal++
		r.example("missing_local", r.Rows)
	} else if !valid {
		p.InvalidLocal++
		r.example("invalid_local", r.Rows)
	} else {
		exists, ambiguous = localKind(wall, loc)
		if !exists {
			p.Nonexistent++
			r.example("nonexistent_local", r.Rows)
		} else if ambiguous {
			p.Ambiguous++
			r.example("ambiguous_local", r.Rows)
		}
	}
	switch {
	case !ok || !exists:
		p.Uncheckable++
	case at.In(loc).Format(civilLayout) != local:
		p.Mismatched++
		r.example("mismatched", r.Rows)
	default:
		p.Matched++
		if ambiguous {
			p.AmbiguousMatched++
		}
	}
	return at, ok
}

func (r *Report) device(at time.Time, validUTC bool, raw string) {
	d := &r.Device
	t, ok := parse(raw, utcLayout)
	switch {
	case raw == "":
		d.Missing++
		r.example("missing_device", r.Rows)
	case !ok:
		d.Invalid++
		r.example("invalid_device", r.Rows)
	case !validUTC:
		d.Uncheckable++
	case t.After(at):
		d.Future++
		r.example("future_device", r.Rows)
	default:
		delay := at.Unix() - t.Unix()
		if d.MaxObserved == nil || delay > *d.MaxObserved {
			d.MaxObserved = &delay
		}
		if delay > r.Config.MaxDelay {
			d.Delayed++
			r.example("delayed_device", r.Rows)
		} else {
			d.WithinLimit++
		}
	}
}

// Read one bounded, single-line CSV record at a time. Never include a field
// value or an ID in errors or in the output.
func readRows(in io.Reader, visit func([]string)) (string, error) {
	limited := &io.LimitedReader{R: in, N: maxBytes + 1}
	h := sha256.New()
	scan := bufio.NewScanner(io.TeeReader(limited, h))
	scan.Buffer(make([]byte, maxLine+2), maxLine+2)
	var line int
	var source strings.Reader
	buffer := bufio.NewReader(&source)
	for scan.Scan() {
		line++
		if limited.N == 0 {
			return "", errors.New("input exceeds 16 MiB")
		}
		if line > maxRows+1 {
			return "", errors.New("input exceeds 100000 records")
		}
		s := scan.Text()
		if len(s) > maxLine || !utf8.ValidString(s) || strings.ContainsAny(s, "\x00\r") {
			return "", fmt.Errorf("invalid or oversized line %d", line)
		}
		if line == 1 {
			if s != header {
				return "", errors.New("expected header " + header)
			}
			continue
		}
		source.Reset(s)
		buffer.Reset(&source)
		reader := csv.NewReader(buffer)
		reader.FieldsPerRecord = 5
		row, err := reader.Read()
		if err != nil || row[0] == "" || len(row[0]) > 128 || strings.TrimSpace(row[0]) != row[0] {
			return "", fmt.Errorf("invalid CSV or id at line %d", line)
		}
		visit(row)
	}
	if scan.Err() != nil {
		return "", fmt.Errorf("read failure or oversized line %d", line+1)
	}
	if line == 0 {
		return "", errors.New("expected header " + header)
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// Audit counts every row for pair and delay diagnostics. Only a parseable UTC
// snapshot can establish a timeline key, even when its local label disagrees.
func Audit(c Config, in io.Reader) (Report, error) {
	loc, err := c.location()
	if err != nil {
		return Report{}, err
	}
	out := Report{Schema: "civic-clock-audit/v1", Config: c, Examples: map[string][]int{}}
	timeline := make(map[key]*entry)
	out.InputSHA256, err = readRows(in, func(row []string) {
		out.Rows++
		at, ok := out.pair(row[1], row[2], loc)
		out.device(at, ok, row[3])
		if ok {
			out.observe(timeline, key{row[0], at.Unix()}, variant{row[2], row[3], row[4]})
		}
	})
	if err != nil {
		return Report{}, err
	}
	out.gaps(timeline)
	return out, nil
}

type key struct {
	id  string
	utc int64
}
type variant struct{ local, device, value string }
type entry struct {
	record int
	first  variant
	others map[variant]bool
}

func (r *Report) observe(timeline map[key]*entry, k key, v variant) {
	e := timeline[k]
	switch {
	case e == nil:
		timeline[k] = &entry{record: r.Rows, first: v}
		r.Timeline.Keys++
	case e.first == v || e.others[v]:
		r.Timeline.DuplicateRows++
		r.example("duplicate", r.Rows)
	default:
		if e.others == nil {
			r.Timeline.ConflictKeys++
			r.example("conflict", r.Rows)
			e.others = make(map[variant]bool)
		}
		e.others[v] = true
	}
}

func (r *Report) gaps(timeline map[key]*entry) {
	keys := make([]key, 0, len(timeline))
	for k := range timeline {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b key) int {
		if a.id != b.id {
			return strings.Compare(a.id, b.id)
		}
		return cmp.Compare(a.utc, b.utc)
	})
	for i, k := range keys {
		if i == 0 || k.id != keys[i-1].id {
			r.Timeline.IDs++
			continue
		}
		elapsed := k.utc - keys[i-1].utc
		if elapsed%r.Config.Cadence != 0 {
			r.Timeline.Irregular++
			r.example("irregular_interval", timeline[k].record)
		} else if elapsed > r.Config.Cadence {
			r.Timeline.GapIntervals++
			r.Timeline.MissingSlots += elapsed/r.Config.Cadence - 1
			r.example("gap", timeline[k].record)
		}
	}
}
