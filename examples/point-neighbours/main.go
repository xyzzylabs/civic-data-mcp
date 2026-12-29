// Command point-neighbours matches two point layers from one NDJSON request per line.
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"slices"
	"unicode/utf8"
)

const (
	maxLine    = 16 << 20
	maxOrigins = 3000
	maxTargets = 50000
	earthMM    = 6371000 * 1000.0
	radians    = math.Pi / 180
)

var (
	validID = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
	invalid = errors.New("invalid point query")
)

type point struct {
	id               string
	lat, lon, cosLat float64
}

type query struct {
	radiusMM         int64
	origins, targets []point
}

type match struct {
	ID         string `json:"id"`
	DistanceMM int64  `json:"distance_mm"`
}

type row struct {
	ID         string  `json:"id"`
	Nearest    string  `json:"nearest"`
	DistanceMM int64   `json:"distance_mm"`
	Matches    []match `json:"matches"`
}

func take(d *json.Decoder, want any) bool {
	v, err := d.Token()
	return err == nil && v == want
}

// All fields are required. Check decoded keys before a repeated key can overwrite one.
func object(d *json.Decoder, size int, field func(string) error) error {
	if !take(d, json.Delim('{')) {
		return invalid
	}
	seen := make(map[string]bool, size)
	for range size {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			return invalid
		}
		seen[key] = true
		if err := field(key); err != nil {
			return err
		}
	}
	if !take(d, json.Delim('}')) {
		return invalid
	}
	return nil
}

func readPoint(d *json.Decoder) (point, error) {
	var p point
	err := object(d, 3, func(key string) error {
		token, err := d.Token()
		if err != nil {
			return invalid
		}
		switch key {
		case "id":
			id, ok := token.(string)
			if !ok || !validID.MatchString(id) {
				return invalid
			}
			p.id = id
		case "lat", "lon":
			number, ok := token.(json.Number)
			if !ok {
				return invalid
			}
			v, err := number.Float64()
			if err != nil || math.IsNaN(v) || math.Abs(v) > 180 {
				return invalid
			}
			if key == "lat" {
				if math.Abs(v) > 90 {
					return invalid
				}
				p.lat, p.cosLat = v, math.Cos(v*radians)
			} else {
				p.lon = v
			}
		default:
			return invalid
		}
		return nil
	})
	return p, err
}

func layer(d *json.Decoder, limit int) ([]point, error) {
	if !take(d, json.Delim('[')) {
		return nil, invalid
	}
	var points []point
	ids := make(map[string]bool)
	for d.More() {
		if len(points) == limit {
			return nil, invalid
		}
		p, err := readPoint(d)
		if err != nil || ids[p.id] {
			return nil, invalid
		}
		ids[p.id] = true
		points = append(points, p)
	}
	if len(points) == 0 || !take(d, json.Delim(']')) {
		return nil, invalid
	}
	return points, nil
}

func parse(line []byte) (query, error) {
	var q query
	if len(line) > maxLine || !utf8.Valid(line) {
		return q, invalid
	}
	d := json.NewDecoder(bytes.NewReader(line))
	d.UseNumber()
	err := object(d, 4, func(key string) error {
		switch key {
		case "schema":
			if !take(d, "point_query/v1") {
				return invalid
			}
		case "radius_m":
			token, err := d.Token()
			number, ok := token.(json.Number)
			if err != nil || !ok {
				return invalid
			}
			m, err := number.Int64()
			if err != nil || m < 1 || m > 10000 {
				return invalid
			}
			q.radiusMM = m * 1000
		case "origins":
			var err error
			q.origins, err = layer(d, maxOrigins)
			return err
		case "targets":
			var err error
			q.targets, err = layer(d, maxTargets)
			return err
		default:
			return invalid
		}
		return nil
	})
	if err != nil {
		return q, err
	}
	if _, err := d.Token(); err != io.EOF {
		return q, invalid
	}
	return q, nil
}

func distanceMM(a, b point) int64 {
	dlon := math.Abs(b.lon - a.lon)
	if dlon > 180 {
		dlon = 360 - dlon
	}
	x := math.Sin((b.lat - a.lat) * (radians / 2))
	y := math.Sin(dlon * (radians / 2))
	h := min(1.0, max(0.0, x*x+a.cosLat*b.cosLat*y*y))
	return int64(math.Round(2 * earthMM * math.Atan2(math.Sqrt(h), math.Sqrt(1-h))))
}

func compare(a, b match) int {
	if a.DistanceMM != b.DistanceMM {
		return cmp.Compare(a.DistanceMM, b.DistanceMM)
	}
	return cmp.Compare(a.ID, b.ID)
}

func neighbours(origin point, targets []point, radiusMM int64) row {
	best := match{DistanceMM: math.MaxInt64}
	hits := make([]match, 0)
	for _, target := range targets {
		m := match{ID: target.id, DistanceMM: distanceMM(origin, target)}
		// Global nearest and radius membership use the same rounded distance.
		if compare(m, best) < 0 {
			best = m
		}
		if m.DistanceMM <= radiusMM {
			hits = append(hits, m)
		}
	}
	slices.SortFunc(hits, compare)
	return row{ID: origin.id, Nearest: best.ID, DistanceMM: best.DistanceMM, Matches: hits}
}

// Validate the entire query before streaming its response one origin at a time.
func writeResponse(w *bufio.Writer, q query) error {
	slices.SortFunc(q.origins, func(a, b point) int { return cmp.Compare(a.id, b.id) })
	if _, err := w.WriteString(`{"schema":"point_matches/v1","rows":[`); err != nil {
		return err
	}
	for i, origin := range q.origins {
		if i > 0 {
			if err := w.WriteByte(','); err != nil {
				return err
			}
		}
		raw, err := json.Marshal(neighbours(origin, q.targets, q.radiusMM))
		if err != nil {
			return err
		}
		if _, err := w.Write(raw); err != nil {
			return err
		}
	}
	if _, err := w.WriteString("]}\n"); err != nil {
		return err
	}
	return w.Flush()
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) != 0 {
		return invalid
	}
	s := bufio.NewScanner(in)
	s.Buffer(make([]byte, 64<<10), maxLine+2) // allow the line ending
	w := bufio.NewWriter(out)
	for s.Scan() {
		q, err := parse(s.Bytes())
		if err != nil {
			return err
		}
		if err := writeResponse(w, q); err != nil {
			return err
		}
	}
	return s.Err()
}

func main() {
	if run(os.Args[1:], os.Stdin, os.Stdout) != nil {
		fmt.Fprintln(os.Stderr, "point query failed")
		os.Exit(1)
	}
}
