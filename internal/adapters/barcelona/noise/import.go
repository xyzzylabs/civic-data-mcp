package noise

import (
	"archive/zip"
	"bufio"
	"bytes"
	"io"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	maxCSV   = 768 << 20
	maxRows  = 12_000_000
	maxIDs   = 1024
	maxCells = 250_000
)

// One bit per second in the hour. Repeated keys remain numeric rows even
// when their levels differ. No ordering assumption about the input.
type seconds [57]uint64

func (s *seconds) mark(t int) bool {
	mask := uint64(1) << (t % 64)
	repeated := s[t/64]&mask != 0
	s[t/64] |= mask
	return repeated
}

func parse(f *os.File, m *Manifest, start, end time.Time) ([]Hour, error) {
	var magic [4]byte
	if _, err := f.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "PK\x03\x04" {
		return nil, fail("unsupported_format", "expected a ZIP local header")
	}
	z, err := zip.NewReader(f, m.Bytes)
	if err != nil || len(z.File) != 1 {
		return nil, fail("unsupported_format", "expected a ZIP with exactly one CSV member")
	}
	member := z.File[0]
	if member.Name != m.Member || !member.Mode().IsRegular() || member.Flags&1 != 0 {
		return nil, fail("unsupported_format", "unexpected or unsafe archive member")
	}
	if member.UncompressedSize64 > maxCSV {
		return nil, fail("budget_exceeded", "CSV too large")
	}
	body, err := member.Open()
	if err != nil {
		return nil, fail("unsupported_format", "cannot open CSV member")
	}
	defer body.Close()
	// Read to EOF to force CRC and length checks, including on the last line.
	limited := &io.LimitedReader{R: body, N: maxCSV + 1}
	hours, err := scan(limited, m, start, end)
	if err != nil {
		return nil, err
	}
	m.CSVBytes = maxCSV + 1 - limited.N
	if limited.N == 0 || uint64(m.CSVBytes) != member.UncompressedSize64 {
		return nil, fail("unsupported_format", "unexpected CSV size")
	}
	return hours, nil
}

// This export is a strict, unquoted, four-field UTF-8 dialect. Bound physical
// lines before splitting so a malformed field cannot grow with the archive.
func scan(r io.Reader, m *Manifest, start, end time.Time) ([]Hour, error) {
	lines := bufio.NewScanner(r)
	lines.Buffer(make([]byte, 4096), 4096)
	if !lines.Scan() || !bytes.Equal(bytes.TrimPrefix(lines.Bytes(), []byte("\xef\xbb\xbf")), []byte(Header)) {
		return nil, fail("schema_changed", "expected "+Header)
	}
	n := int(end.Sub(start) / time.Hour)
	hours := make([]Hour, n)
	var energy []energyHour
	if m.Transform == snapshot.EnergyTransform {
		energy = make([]energyHour, n)
		for i := range energy {
			energy[i] = make(energyHour)
		}
	}
	seen := make([]map[string]*seconds, n)
	names := make(map[string]string)
	localZ := make(map[string]bool)
	var first, last time.Time
	cells := 0
	for lines.Scan() {
		m.Clock.Total++
		if m.Clock.Total > maxRows {
			return nil, fail("budget_exceeded", "row limit exceeded")
		}
		line := lines.Text()
		if !utf8.ValidString(line) || strings.ContainsAny(line, "\"\x00\r") || strings.Count(line, ",") != 3 {
			return nil, rowError(m.Clock.Total+1, "expected four unquoted UTF-8 fields")
		}
		u, rest, _ := strings.Cut(line, ",")
		l, rest, _ := strings.Cut(rest, ",")
		id, v, _ := strings.Cut(rest, ",")
		utc, e1 := time.Parse(time.RFC3339, u)
		local, e2 := time.Parse(time.RFC3339, l)
		if e1 != nil || e2 != nil || len(u) != 20 || !strings.HasSuffix(u, "Z") || (len(l) != 20 && len(l) != 25) {
			return nil, rowError(m.Clock.Total+1, "expected second-resolution RFC3339 timestamps and UTC Z")
		}
		if !utc.Equal(local) {
			return nil, rowError(m.Clock.Total+1, "timestamp pair denotes different instants")
		}
		_, actual := utc.In(start.Location()).Zone()
		_, given := local.Zone()
		z := strings.HasSuffix(l, "Z")
		if !z && (given != actual || !strings.HasSuffix(l, ":00")) {
			return nil, rowError(m.Clock.Total+1, "invalid Barcelona offset")
		}
		if utc.Before(start) || !utc.Before(end) {
			return nil, fail("outside_coverage", "observed timestamp outside declared month")
		}
		if first.IsZero() || utc.Before(first) {
			first = utc
		}
		if utc.After(last) {
			last = utc
		}
		elapsed := int(utc.Unix() - start.Unix())
		i := elapsed / 3600
		c := &hours[i].Counts
		id = strings.TrimSpace(id)
		if z {
			m.Clock.LocalZRows++
		}
		if id == "" || id == "NA" {
			c.MissingID++
			continue
		}
		if len(id) > 64 || strings.IndexFunc(id, func(r rune) bool { return r < 32 }) >= 0 {
			return nil, rowError(m.Clock.Total+1, "invalid installation ID")
		}
		key, ok := names[id]
		if !ok {
			if len(names) >= maxIDs {
				return nil, fail("budget_exceeded", "installation limit exceeded")
			}
			key = strings.Clone(id)
			names[key] = key
		}
		if z {
			localZ[key] = true
		}
		v = strings.TrimSpace(v)
		value, err := strconv.ParseFloat(v, 64)
		valid := err == nil && !math.IsNaN(value) && !math.IsInf(value, 0) && !strings.ContainsAny(v, "_xX")
		if energy != nil {
			energy[i].add(&hours[i], key, utc.Minute(), value, valid)
		}
		if !valid {
			if v == "" || v == "NA" {
				c.MissingValue++
			} else {
				c.InvalidValue++
			}
			continue
		}
		if seen[i] == nil {
			seen[i] = make(map[string]*seconds)
		}
		mask := seen[i][key]
		if mask == nil {
			cells++
			if cells > maxCells {
				return nil, fail("budget_exceeded", "ID-hour limit exceeded")
			}
			mask = new(seconds)
			seen[i][key] = mask
			hours[i].IDs = append(hours[i].IDs, key)
		}
		if m.Transform == snapshot.LevelTransform || energy != nil {
			if hours[i].Levels == nil {
				hours[i].Levels = make(map[string]snapshot.Levels)
			}
			x := hours[i].Levels[key]
			if x.Rows == 0 {
				x.Min = value
				x.Max = value
			}
			x.Rows++
			x.Min = min(x.Min, value)
			x.Max = max(x.Max, value)
			hours[i].Levels[key] = x
		}
		if mask.mark(elapsed % 3600) {
			c.DuplicateRows++
		}
		c.Rows++
	}
	if lines.Err() != nil {
		return nil, fail("unsupported_format", "CSV read, line limit, size or checksum failure")
	}
	if m.Clock.Total == 0 {
		return nil, fail("outside_coverage", "no observed timestamps")
	}
	for i := range hours {
		sort.Strings(hours[i].IDs)
		m.Counts.Add(hours[i].Counts)
	}
	m.Clock.LocalZIDs = len(localZ)
	m.ObservedFirstUTC = first.Format(time.RFC3339)
	m.ObservedLastUTC = last.Format(time.RFC3339)
	return hours, nil
}
