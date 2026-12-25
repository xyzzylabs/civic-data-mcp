// Command civic-reanalysis replays a pinned sequence of Barcelona POWER
// files through the same provider adapter used by the online importer.
package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type item struct {
	Month string `json:"month"`
	Date  string `json:"access_date"`
	URL   string `json:"url"`
	Hash  string `json:"sha256"`
}

var invalid = errors.New("invalid reanalysis plan, clock or archived bytes")

func measurement(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', 2, 64)
}

func capture(dir string, entry item, start, end time.Time) (*weather.PowerIndex, error) {
	profile := &snapshot.Profile{Power: &snapshot.PowerPoint{Lat: 41.38272, Lon: 2.17703}, City: "barcelona", Title: "Barcelona NASA POWER MERRA-2 hourly reanalysis"}
	adapter := weather.PowerAdapter("pack:barcelona:power", profile)
	pin := snapshot.Pin{File: "barcelona-power-" + entry.Month + ".csv", URL: entry.URL, SHA256: entry.Hash, Catalogue: weather.PowerCatalogue}
	m, e := adapter.Describe(pin, start)
	if e != nil {
		return nil, e
	}
	path := filepath.Join(dir, entry.Month+".csv")
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > 1<<20 {
		return nil, invalid
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	verify := func() bool {
		b, e := io.ReadAll(io.NewSectionReader(f, 0, st.Size()+1))
		return e == nil && int64(len(b)) == st.Size() && snapshot.Hash(b) == entry.Hash
	}
	if !verify() {
		return nil, invalid
	}
	m.Bytes = st.Size()
	m.DeclaredMonth = entry.Month
	data, e := adapter.Read(f, &m, start, end)
	if e != nil {
		return nil, e
	}
	if !verify() {
		return nil, invalid
	}
	raw, e := json.Marshal(data)
	if e != nil {
		return nil, e
	}
	return weather.DecodePower(m, raw)
}

func replay(dir string, plan io.Reader, out io.Writer) error {
	var list []item
	d := json.NewDecoder(plan)
	d.DisallowUnknownFields()
	if d.Decode(&list) != nil || len(list) == 0 || len(list) > 24 || d.Decode(new(any)) != io.EOF {
		return invalid
	}
	var table bytes.Buffer
	w := csv.NewWriter(&table)
	w.Write([]string{"utc", "power_temperature_c", "power_rain_mm", "source_month"})
	var last time.Time
	for _, entry := range list {
		start, end, e := snapshot.Month(entry.Month, "Europe/Madrid")
		_, de := time.Parse(time.DateOnly, entry.Date)
		if e != nil || de != nil || !last.IsZero() && !last.Equal(start) {
			return invalid
		}
		idx, e := capture(dir, entry, start, end)
		if e != nil {
			return fmt.Errorf("%s: %w", entry.Month, e)
		}
		for t := start; t.Before(end); t = t.Add(time.Hour) {
			h := idx.At(t)
			w.Write([]string{t.UTC().Format(time.RFC3339), measurement(h.TemperatureC), measurement(h.PrecipitationMM), entry.Month})
		}
		last = end
	}
	w.Flush()
	if w.Error() != nil {
		return w.Error()
	}
	_, e := table.WriteTo(out)
	return e
}
func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: civic-reanalysis DIR PLAN")
		os.Exit(2)
	}
	f, e := os.Open(os.Args[2])
	if e == nil {
		defer f.Close()
		e = replay(os.Args[1], f, os.Stdout)
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
