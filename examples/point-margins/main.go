// Command point-margins adds signed offsets to one widened point-neighbours query per line.
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"
)

const (
	maxInput      = 16 << 20
	maxChild      = 16 << 20
	maxOutput     = 32 << 20
	timeout       = 30 * time.Second
	maxDistanceMM = 20015086796 // Largest possible rounded distance in the child protocol.
)

var (
	invalid = errors.New("point margin query failed")
	validID = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
)

type point struct {
	ID  string  `json:"id"`
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

type query struct {
	Schema  string  `json:"schema"`
	Radius  int     `json:"radius_m"`
	Margin  int     `json:"-"`
	Origins []point `json:"origins"`
	Targets []point `json:"targets"`
}

type candidate struct {
	ID       string `json:"id"`
	Distance int64  `json:"distance_mm"`
	Offset   int64  `json:"offset_mm"`
}

type row struct {
	ID         string      `json:"id"`
	Nearest    string      `json:"nearest"`
	Distance   int64       `json:"distance_mm"`
	Offset     int64       `json:"offset_mm"`
	Candidates []candidate `json:"candidates"`
}

type result struct {
	Schema string `json:"schema"`
	Radius int    `json:"radius_m"`
	Margin int    `json:"margin_m"`
	Rows   []row  `json:"rows"`
}

// Both protocols have exact, required keys. Decode each key once, including escaped names.
type field func(*json.Decoder) error

func object(d *json.Decoder, fields map[string]field) error {
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return invalid
	}
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || fields[key] == nil || fields[key](d) != nil {
			return invalid
		}
		delete(fields, key)
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') || len(fields) != 0 {
		return invalid
	}
	return nil
}

func scalar[T string | int | int64 | float64](out *T) field {
	return func(d *json.Decoder) error {
		var value *T
		if err := d.Decode(&value); err != nil || value == nil {
			return invalid
		}
		*out = *value
		return nil
	}
}

func array[T any](out *[]T, limit int, read func(*json.Decoder, *T) error) field {
	return func(d *json.Decoder) error {
		if t, err := d.Token(); err != nil || t != json.Delim('[') {
			return invalid
		}
		*out = []T{}
		for d.More() {
			var item T
			if len(*out) == limit || read(d, &item) != nil {
				return invalid
			}
			*out = append(*out, item)
		}
		if t, err := d.Token(); err != nil || t != json.Delim(']') {
			return invalid
		}
		return nil
	}
}

func decode(raw []byte, fields map[string]field) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	if !utf8.Valid(raw) || object(d, fields) != nil {
		return invalid
	}
	if _, err := d.Token(); err != io.EOF {
		return invalid
	}
	return nil
}

func layer(points *[]point, limit int) field {
	seen := map[string]bool{}
	return array(points, limit, func(d *json.Decoder, p *point) error {
		err := object(d, map[string]field{"id": scalar(&p.ID), "lat": scalar(&p.Lat), "lon": scalar(&p.Lon)})
		if err != nil || !validID.MatchString(p.ID) || seen[p.ID] ||
			p.Lat < -90 || p.Lat > 90 || p.Lon < -180 || p.Lon > 180 {
			return invalid
		}
		seen[p.ID] = true
		return nil
	})
}

func parse(raw []byte) (query, error) {
	var q query
	if len(raw) > maxInput {
		return q, invalid
	}
	err := decode(raw, map[string]field{
		"schema": scalar(&q.Schema), "radius_m": scalar(&q.Radius), "margin_m": scalar(&q.Margin),
		"origins": layer(&q.Origins, 3000), "targets": layer(&q.Targets, 50000),
	})
	if err != nil || q.Schema != "point_margin_query/v1" || len(q.Origins) == 0 || len(q.Targets) == 0 ||
		q.Radius < 1 || q.Radius > 10000 || q.Margin < 0 || q.Margin > 1000 || q.Radius+q.Margin > 10000 {
		return q, invalid
	}
	slices.SortFunc(q.Origins, func(a, b point) int { return cmp.Compare(a.ID, b.ID) })
	return q, nil
}

func margins(q query, raw []byte) (result, error) {
	out := result{Radius: q.Radius, Margin: q.Margin}
	if len(raw) == 0 || len(raw) > maxChild || raw[len(raw)-1] != '\n' || bytes.IndexByte(raw, '\n') != len(raw)-1 {
		return out, invalid
	}
	readMatch := func(d *json.Decoder, m *candidate) error {
		return object(d, map[string]field{"id": scalar(&m.ID), "distance_mm": scalar(&m.Distance)})
	}
	readRow := func(d *json.Decoder, r *row) error {
		return object(d, map[string]field{
			"id": scalar(&r.ID), "nearest": scalar(&r.Nearest), "distance_mm": scalar(&r.Distance),
			"matches": array(&r.Candidates, len(q.Targets), readMatch),
		})
	}
	err := decode(raw, map[string]field{"schema": scalar(&out.Schema), "rows": array(&out.Rows, len(q.Origins), readRow)})
	if err != nil || out.Schema != "point_matches/v1" || len(out.Rows) != len(q.Origins) {
		return out, invalid
	}
	targets := make(map[string]bool, len(q.Targets))
	for _, p := range q.Targets {
		targets[p.ID] = true
	}
	base, wide := int64(q.Radius)*1000, int64(q.Radius+q.Margin)*1000
	for i := range out.Rows {
		r := &out.Rows[i]
		if r.ID != q.Origins[i].ID || !targets[r.Nearest] || r.Distance < 0 || r.Distance > maxDistanceMM ||
			(r.Distance <= wide) != (len(r.Candidates) > 0) {
			return out, invalid
		}
		r.Offset = r.Distance - base
		seen := map[string]bool{}
		for j := range r.Candidates {
			m := &r.Candidates[j]
			if !targets[m.ID] || seen[m.ID] || m.Distance < 0 || m.Distance > wide {
				return out, invalid
			}
			if j == 0 {
				if m.ID != r.Nearest || m.Distance != r.Distance {
					return out, invalid
				}
			} else {
				prev := r.Candidates[j-1]
				if prev.Distance > m.Distance || (prev.Distance == m.Distance && prev.ID >= m.ID) {
					return out, invalid
				}
			}
			seen[m.ID] = true
			m.Offset = m.Distance - base
		}
	}
	out.Schema = "point_margins/v1"
	return out, nil
}

// Stop the child at the byte limit. Never forward a prefix or raw diagnostics.
type capture struct {
	data   bytes.Buffer
	limit  int
	cancel context.CancelFunc
}

func (c *capture) Write(p []byte) (int, error) {
	if len(p) > c.limit-c.data.Len() {
		c.cancel()
		return 0, invalid
	}
	return c.data.Write(p)
}

func invoke(path string, q query) ([]byte, error) {
	q.Schema = "point_query/v1"
	q.Radius += q.Margin
	raw, err := json.Marshal(q)
	if err != nil || len(raw) > maxInput {
		return nil, invalid
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path)
	cmd.Env = []string{}
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(append(raw, '\n'))
	stdout := &capture{limit: maxChild, cancel: cancel}
	cmd.Stdout = stdout
	cmd.Stderr = &capture{limit: 0, cancel: cancel}
	if err := cmd.Run(); err != nil || ctx.Err() != nil {
		return nil, invalid
	}
	return stdout.data.Bytes(), nil
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) != 1 || !filepath.IsAbs(args[0]) {
		return invalid
	}
	info, err := os.Stat(args[0])
	if err != nil || !info.Mode().IsRegular() {
		return invalid
	}
	s := bufio.NewScanner(in)
	s.Buffer(make([]byte, 64<<10), maxInput+2)
	for s.Scan() {
		q, err := parse(s.Bytes())
		if err != nil {
			return err
		}
		raw, err := invoke(args[0], q)
		if err != nil {
			return err
		}
		response, err := margins(q, raw)
		if err != nil {
			return err
		}
		line, err := json.Marshal(response)
		if err != nil || len(line)+1 > maxOutput {
			return invalid
		}
		if _, err := out.Write(append(line, '\n')); err != nil {
			return err
		}
	}
	return s.Err()
}

func main() {
	if run(os.Args[1:], os.Stdin, os.Stdout) != nil {
		fmt.Fprintln(os.Stderr, invalid)
		os.Exit(1)
	}
}
