// Command power-region matches a local ICGC seat register to verified POWER
// snapshots. A shared cell always retains the actual query's evidence ID.
package main

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
)

type seat struct {
	Code string  `json:"codi_municipi_ine"`
	Name string  `json:"municipi"`
	Seat string  `json:"cap_de_municipi"`
	Lat  float64 `json:"latitud,string"`
	Lon  float64 `json:"longitud,string"`
}

type point = snapshot.PowerPoint

func (s seat) query() point {
	return point{Lat: math.Round(s.Lat*1e5) / 1e5, Lon: math.Round(s.Lon*1e5) / 1e5}
}

// Native MERRA-2 nodes start at -90, -180. Both axes have a node
// at zero. Choose the nearest node per axis, using original coordinates.
func grid(lat, lon float64) point {
	return point{Lat: math.Round(lat/0.5) * 0.5, Lon: math.Round(lon/0.625) * 0.625}
}

type sample struct {
	code     string
	coverage service.WeatherCoverage
}

var ine = regexp.MustCompile("^[0-9]{5}$")

func report(out io.Writer, seats []seat, series []service.WeatherCoverage) error {
	if len(seats) == 0 {
		return fmt.Errorf("empty seat register")
	}
	sort.Slice(seats, func(i, j int) bool { return seats[i].Code < seats[j].Code })
	register := map[point]seat{}
	for i, s := range seats {
		if !ine.MatchString(s.Code) || s.Name == "" || s.Seat == "" || s.Lat < 40 || s.Lat > 43.5 || s.Lon <= 0 || s.Lon > 4 ||
			i > 0 && seats[i-1].Code == s.Code {
			return fmt.Errorf("invalid or duplicate municipality %q", s.Code)
		}
		p := s.query()
		if _, exists := register[p]; exists || grid(s.Lat, s.Lon) != grid(p.Lat, p.Lon) {
			return fmt.Errorf("ambiguous rounded point for %s", s.Code)
		}
		register[p] = s
	}
	direct := map[string]sample{}
	cells := map[point]sample{}
	for _, c := range series {
		if c.Reanalysis == nil || len(c.Stations) != 1 {
			return fmt.Errorf("expected a single model series")
		}
		s, ok := register[c.Reanalysis.Point]
		if !ok {
			return fmt.Errorf("unmatched query point for %s", c.Reanalysis.City)
		}
		k := grid(s.Lat, s.Lon)
		prev, found := cells[k]
		if found && prev.coverage.Reanalysis.SeriesSHA256 != c.Reanalysis.SeriesSHA256 {
			return fmt.Errorf("conflicting model series for grid node %v", k)
		}
		if _, exists := direct[s.Code]; exists {
			return fmt.Errorf("select one revision for %s", s.Code)
		}
		direct[s.Code] = sample{s.Code, c}
		// Stable representative for seats without a direct request.
		if !found || s.Code < prev.code {
			cells[k] = direct[s.Code]
		}
	}
	w := csv.NewWriter(out)
	if err := w.Write([]string{"ine", "municipality", "seat", "latitude", "longitude", "grid_lat", "grid_lon", "method", "query_ine", "query_city", "hours", "temperature_hours", "precipitation_hours", "complete_hours", "incomplete_hours", "series_sha256", "snapshot_id", "evidence_id"}); err != nil {
		return err
	}
	num := func(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }
	for _, s := range seats {
		k := grid(s.Lat, s.Lon)
		row := []string{s.Code, s.Name, s.Seat, num(s.Lat), num(s.Lon), num(k.Lat), num(k.Lon)}
		a, ok := direct[s.Code]
		method := "direct"
		if !ok {
			a, ok = cells[k]
			method = "shared_grid"
		}
		if !ok {
			row = append(row, "unavailable", "", "", "", "", "", "", "", "", "", "")
		} else {
			c := a.coverage
			v := c.Stations[0]
			row = append(row, method, a.code, c.Reanalysis.City, strconv.Itoa(c.Hours), strconv.Itoa(v.Temperature),
				strconv.Itoa(v.Precipitation), strconv.Itoa(v.Complete), strconv.Itoa(v.Incomplete),
				c.Reanalysis.SeriesSHA256, c.Request.SnapshotID, c.EvidenceID)
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func run(store, path, month string) error {
	if store == "" || path == "" {
		return fmt.Errorf("supply -store and -seats")
	}
	start, end, err := snapshot.Month(month, "Europe/Madrid")
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var seats []seat
	if err := json.Unmarshal(data, &seats); err != nil {
		return err
	}
	snaps, err := snapshot.List(store)
	if err != nil {
		return err
	}
	var series []service.WeatherCoverage
	for _, snap := range snaps {
		if snap.Source.DeclaredMonth != month || !weather.IsPower(snap.Source) {
			continue
		}
		c, err := service.GetWeatherCoverage(store, service.Request{SnapshotID: snap.ID, Start: start.Format(time.RFC3339), End: end.Format(time.RFC3339), Timezone: "Europe/Madrid", Grain: "hour"})
		if err != nil {
			return err
		}
		series = append(series, c)
	}
	return report(os.Stdout, seats, series)
}

func main() {
	store := flag.String("store", "", "local snapshot store")
	path := flag.String("seats", "", "ICGC municipal seat JSON export")
	month := flag.String("month", "2025-04", "local month (YYYY-MM)")
	flag.Parse()
	if err := run(*store, *path, *month); err != nil {
		log.Fatal(err)
	}
}
