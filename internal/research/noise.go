package research

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"math/bits"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	maxNoiseBytes   = 768 << 20
	maxNoiseCells   = 250000
	maxNoiseRows    = 12000000
	maxNoiseIDs     = 1024
	minNoiseMinutes = 45
)

var noiseMember = regexp.MustCompile(`^[0-9]{4}_[0-9]{2}[a-zA-Z]{3}_XarxaSoroll_EqMonitor_Dades_1Min\.csv$`)

func noiseError(code, detail string) error {
	return &snapshot.Error{Code: code, Message: detail}
}

// The hour key is elapsed UTC time, even on a day with a repeated local hour.
// Separate bit sets keep conflicts quarantined under any input permutation.
type noiseBucket struct {
	levels      [60]float64
	seen, bad   uint64
	first, last int64
	rows        int
}

func (b *noiseBucket) add(unix int64, level float64) {
	if b.rows == 0 || unix < b.first {
		b.first = unix
	}
	if b.rows == 0 || unix > b.last {
		b.last = unix
	}
	b.rows++
	minute := (unix / 60) % 60
	bit := uint64(1) << minute
	if b.seen&bit == 0 {
		b.levels[minute] = level
		b.seen |= bit
	} else if b.levels[minute] != level {
		b.bad |= bit
	}
}

func (b *noiseBucket) median() float64 {
	var values [60]float64
	n := 0
	for mask := b.seen &^ b.bad; mask != 0; mask &= mask - 1 {
		values[n] = b.levels[bits.TrailingZeros64(mask)]
		n++
	}
	slices.Sort(values[:n])
	if n%2 == 1 {
		return values[n/2]
	}
	// Avoid overflow for large, finite values.
	lo, hi := values[n/2-1], values[n/2]
	if math.Abs(lo) > math.MaxFloat64/2 || math.Abs(hi) > math.MaxFloat64/2 {
		return lo/2 + hi/2
	}
	return (lo + hi) / 2
}

type noiseSeries struct {
	id    string
	hours []*noiseBucket
}

func noiseScan(ctx context.Context, r io.Reader, start, end time.Time, excluded map[string]int) (map[string]*noiseSeries, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 4096)
	if !scanner.Scan() || !bytes.Equal(bytes.TrimPrefix(scanner.Bytes(), []byte("\xef\xbb\xbf")), []byte(noise.Header)) {
		return nil, noiseError("schema_changed", "unexpected Barcelona noise header")
	}
	records := make(map[string]*noiseSeries)
	n := int(end.Sub(start) / time.Hour)
	cells, rows := 0, 0
	for scanner.Scan() {
		if rows%8192 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rows++
		if rows > maxNoiseRows {
			return nil, noiseError("budget_exceeded", "noise row limit")
		}
		line := scanner.Bytes()
		if !utf8.Valid(line) || bytes.ContainsAny(line, "\"\r\x00") || bytes.Count(line, []byte(",")) != 3 {
			return nil, noiseError("schema_changed", fmt.Sprintf("invalid noise CSV line %d", rows+1))
		}
		u, rest, _ := bytes.Cut(line, []byte(","))
		l, rest, _ := bytes.Cut(rest, []byte(","))
		key, v, _ := bytes.Cut(rest, []byte(","))
		when, e1 := time.Parse(time.RFC3339, string(u))
		local, e2 := time.Parse(time.RFC3339, string(l))
		_, actual := when.In(start.Location()).Zone()
		_, given := local.Zone()
		if e1 != nil || e2 != nil || len(u) != 20 || u[19] != 'Z' || !when.Equal(local) ||
			!(len(l) == 20 && l[19] == 'Z' || len(l) == 25 && given == actual) {
			return nil, noiseError("schema_changed", fmt.Sprintf("invalid or inconsistent noise clocks on CSV line %d", rows+1))
		}
		if when.Before(start) || !when.Before(end) {
			excluded["outside_month_rows"]++
			continue
		}
		key = bytes.TrimSpace(key)
		if len(key) == 0 || bytes.Equal(key, []byte("NA")) {
			excluded["unkeyed_rows"]++
			continue
		}
		if len(key) > 64 || bytes.IndexFunc(key, func(r rune) bool { return r < 32 }) >= 0 {
			return nil, noiseError("schema_changed", "invalid noise installation identifier")
		}
		v = bytes.TrimSpace(v)
		if len(v) == 0 || bytes.Equal(v, []byte("NA")) {
			excluded["missing_value_rows"]++
			continue
		}
		level, err := strconv.ParseFloat(string(v), 64)
		if err != nil || math.IsNaN(level) || math.IsInf(level, 0) || bytes.ContainsAny(v, "_xX") {
			excluded["invalid_value_rows"]++
			continue
		}
		if level == 0 {
			level = 0
		} // Canonicalize signed zero for order-independent JSON.
		rec := records[string(key)]
		if rec == nil {
			if len(records) >= maxNoiseIDs {
				return nil, noiseError("budget_exceeded", "noise installation limit")
			}
			rec = &noiseSeries{id: string(key), hours: make([]*noiseBucket, n)}
			records[rec.id] = rec
		}
		idx := (when.Unix() - start.Unix()) / 3600
		b := rec.hours[idx]
		if b == nil {
			cells++
			if cells > maxNoiseCells {
				return nil, noiseError("budget_exceeded", "noise installation-hour limit")
			}
			b = new(noiseBucket)
			rec.hours[idx] = b
		}
		b.add(when.Unix(), level)
	}
	if scanner.Err() != nil {
		return nil, noiseError("unsupported_format", "noise CSV read, line limit, size or checksum failure")
	}
	if len(records) == 0 {
		return nil, noiseError("outside_coverage", "no numeric noise measurements in requested month")
	}
	return records, nil
}

// Noise consumes a verified month and dated equipment register. The operator
// verifies both digests before and after this read. A statistic is emitted
// only for a reliably located, active installation with sufficient minutes.
func Noise(ctx context.Context, zipPath, equipmentPath string, start, end time.Time) (Channel, error) {
	if ctx.Err() != nil {
		return Channel{}, ctx.Err()
	}
	if start.Location().String() != noise.Zone || !end.Equal(start.AddDate(0, 1, 0)) || start.Day() != 1 || start.Hour() != 0 || start.Minute() != 0 || start.Second() != 0 || start.Nanosecond() != 0 {
		return Channel{}, noiseError("invalid_request", "expected an entire Madrid civil month")
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return Channel{}, noiseError("missing_file", "noise ZIP unavailable")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 128<<20 {
		return Channel{}, noiseError("unsupported_format", "invalid noise ZIP size or type")
	}
	var magic [4]byte
	if _, err := f.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "PK\x03\x04" {
		return Channel{}, noiseError("unsupported_format", "expected a noise ZIP local header")
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil || len(z.File) != 1 {
		return Channel{}, noiseError("unsupported_format", "expected a ZIP with one noise CSV")
	}
	m := z.File[0]
	if !m.Mode().IsRegular() || m.Flags&1 != 0 || !noiseMember.MatchString(m.Name) || !strings.HasPrefix(m.Name, start.Format("2006_01")) {
		return Channel{}, noiseError("unsupported_edition", "unexpected noise member or month")
	}
	if m.UncompressedSize64 > maxNoiseBytes {
		return Channel{}, noiseError("budget_exceeded", "noise CSV size limit")
	}
	file, err := m.Open()
	if err != nil {
		return Channel{}, noiseError("unsupported_format", "cannot open noise member")
	}
	defer file.Close()
	limiter := &io.LimitedReader{R: file, N: maxNoiseBytes + 1}
	excluded := map[string]int{}
	records, err := noiseScan(ctx, limiter, start, end, excluded)
	if err != nil {
		return Channel{}, err
	}
	if limiter.N == 0 || uint64(maxNoiseBytes+1-limiter.N) != m.UncompressedSize64 {
		return Channel{}, noiseError("unsupported_format", "unexpected noise CSV size")
	}
	return noiseLocate(ctx, start, end, equipmentPath, records, excluded)
}

func noiseLocate(ctx context.Context, start, end time.Time, path string, records map[string]*noiseSeries, excluded map[string]int) (Channel, error) {
	ch := Channel{IDs: len(records), Hours: make([][]Reading, int(end.Sub(start)/time.Hour)), Excluded: excluded}
	var roster *equipment.Index
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return Channel{}, noiseError("missing_file", "noise register unavailable")
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return Channel{}, noiseError("unsupported_format", "invalid noise equipment register")
		}
		// Limit the native register reader to the requested month. The input
		// manifest retains the actual source access date separately.
		meta := snapshot.Manifest{Bytes: st.Size(), AccessDate: end.Format(time.DateOnly), Excluded: &snapshot.Excluded{}}
		raw, err := equipment.Adapter.Read(f, &meta, start, end)
		if err != nil {
			return Channel{}, err
		}
		roster = raw.(*equipment.Index)
		if meta.Excluded.Unkeyed > 0 || meta.Excluded.InvalidCoordinates > 0 {
			excluded["register_unkeyed_rows"] = meta.Excluded.Unkeyed
			excluded["register_invalid_coordinates"] = meta.Excluded.InvalidCoordinates
			ch.UnknownReason = "incomplete_equipment_register"
		}
		for id := range roster.Installations {
			if records[id] == nil {
				records[id] = &noiseSeries{id: id}
			}
		}
	} else {
		ch.UnknownReason = "missing_equipment_register"
	}
	if len(records) > maxNoiseIDs {
		return Channel{}, noiseError("budget_exceeded", "noise roster limit")
	}
	ids := make([]string, 0, len(records))
	for id := range records {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for h := range ch.Hours {
		if ctx.Err() != nil {
			return Channel{}, ctx.Err()
		}
		at := start.Add(time.Duration(h) * time.Hour)
		occupied := false
		for _, id := range ids {
			rec := records[id]
			var b *noiseBucket
			if rec.hours != nil {
				b = rec.hours[h]
			}
			var point equipment.Point
			var located bool
			if roster != nil {
				point, located = roster.At(id, at)
			}
			if !located && b == nil {
				continue
			}
			r := Reading{ID: id, Lat: point.Lat, Lon: point.Lon, Eligible: located && !point.Boundary}
			if !located {
				r.Flags = append(r.Flags, "unlocated")
				ch.Excluded["unlocated_id_hours"]++
				if ch.UnknownReason == "" {
					ch.UnknownReason = "unlocated_noise_reports"
				}
			} else if point.Boundary {
				r.Flags = append(r.Flags, "date_boundary")
				ch.Excluded["date_boundary_id_hours"]++
			}
			if b == nil {
				r.Flags = append(r.Flags, "no_reports")
				ch.Excluded["no_report_id_hours"]++
			} else {
				occupied = true
				ch.Rows += b.rows
				ch.IDHours++
				r.Reports = b.rows
				r.Fresh = bits.OnesCount64(b.seen &^ b.bad)
				r.FirstUnix, r.LastUnix = b.first, b.last
				ch.FreshRows += r.Fresh
				if r.Fresh > 0 {
					ch.FreshIDHours++
				}
				if repeats := b.rows - bits.OnesCount64(b.seen); repeats > 0 {
					ch.Excluded["extra_minute_rows"] += repeats
					r.Flags = append(r.Flags, "duplicate_minutes")
				}
				if b.bad != 0 {
					ch.Excluded["conflicting_minutes"] += bits.OnesCount64(b.bad)
					r.Flags = append(r.Flags, "conflicting_minutes")
				}
				if r.Fresh < minNoiseMinutes {
					r.Flags = append(r.Flags, "insufficient_minutes")
					ch.Excluded["insufficient_minute_id_hours"]++
				} else if r.Eligible {
					median := b.median()
					r.Value = &median
				}
			}
			ch.Hours[h] = append(ch.Hours[h], r)
		}
		if occupied {
			ch.Occupied++
		}
	}
	return ch, nil
}
