// Command civic-weather-audit checks complete Dispensari hours by local month
// from pinned annual CSVs in a read-only store. No data are downloaded.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type availability struct {
	Temperature int `json:"temperature_hours"`
	Rain        int `json:"precipitation_hours"`
	Complete    int `json:"complete_hours"`
	Wet         int `json:"wet_hours"`
	Dry         int `json:"dry_hours"`
}
type month struct {
	Name     string        `json:"month"`
	Expected int           `json:"expected_hours"`
	State    string        `json:"state"`
	Reason   string        `json:"reason,omitempty"`
	Coverage *availability `json:"coverage"`
}
type source struct {
	ID         string       `json:"snapshot_id"`
	Pin        snapshot.Pin `json:"input"`
	AccessDate string       `json:"access_date"`
	Rights     string       `json:"rights"`
}
type report struct {
	Schema  string         `json:"schema"`
	Zone    string         `json:"timezone"`
	Rule    string         `json:"rule"`
	Sources map[int]source `json:"sources"`
	Months  []month        `json:"months"`
}

func checkFile(f *os.File, m snapshot.Manifest) error {
	h := sha256.New()
	n, err := io.Copy(h, io.NewSectionReader(f, 0, m.Bytes+1))
	if err != nil || n != m.Bytes || hex.EncodeToString(h.Sum(nil)) != m.Input.SHA256 {
		return errors.New("Dispensari CSV digest mismatch")
	}
	return nil
}

// Reuse the production adapter on each elapsed month. The original index
// describes one month only. A cadence or duplicate failure must never
// masquerade as zero rainfall or as zero reported hours.
func scanMonth(f *os.File, m snapshot.Manifest, row *month) error {
	start, end, err := snapshot.Month(row.Name, weather.PortAdapter.Zone)
	if err != nil {
		return err
	}
	desc, err := weather.PortAdapter.Describe(m.Input, start)
	if err != nil {
		return err
	}
	desc.Bytes = m.Bytes
	data, err := weather.PortAdapter.Read(f, &desc, start, end)
	if err != nil {
		var e *snapshot.Error
		if !errors.As(err, &e) {
			return err
		}
		switch e.Code {
		case "outside_coverage":
			row.Coverage = &availability{}
		case "schema_changed", "ambiguous_edition": // Keep unavailable counts null.
		default:
			return err
		}
		row.State, row.Reason = e.Code, e.Message
		return nil
	}
	row.State = "measured"
	a := &availability{}
	for _, h := range data.([]weather.Hour) {
		if h.TemperatureC != nil {
			a.Temperature++
		}
		if h.PrecipitationMM != nil {
			a.Rain++
			if *h.PrecipitationMM > 0 {
				a.Wet++
			} else {
				a.Dry++
			}
			if h.TemperatureC != nil {
				a.Complete++
			}
		}
	}
	row.Coverage = a
	return nil
}

func (r *report) year(root, id string, first, last int) error {
	m, _, err := snapshot.LoadIndex(root, id)
	if err != nil {
		return err
	}
	start, _, err := snapshot.Month(m.DeclaredMonth, r.Zone)
	year := start.Year()
	if err != nil || m.Transform != weather.PortVersion || m.Timezone != r.Zone || m.Input.Synthetic || !strings.HasSuffix(m.Input.File, weather.PortSuffix) || m.Bytes <= 0 || m.Bytes > 8<<20 {
		return errors.New("expected a verified annual Dispensari snapshot")
	}
	if year < first || year > last {
		return errors.New("input year falls outside requested range")
	}
	if _, ok := r.Sources[year]; ok {
		return errors.New("supply one annual edition per year")
	}
	filename, _ := snapshot.Filenames(m)
	f, err := os.Open(filepath.Join(root, id, filename))
	if err != nil {
		return err
	}
	defer f.Close()
	if err := checkFile(f, m); err != nil {
		return err
	}
	for i := range 12 {
		if err := scanMonth(f, m, &r.Months[(year-first)*12+i]); err != nil {
			return err
		}
	}
	if err := checkFile(f, m); err != nil {
		return err
	}
	r.Sources[year] = source{id, m.Input, m.AccessDate, m.Rights}
	return nil
}

func audit(root string, first, last int, ids []string) (report, error) {
	if first < 2000 || last > 2099 || last < first || last-first >= 10 || root == "" || len(ids) == 0 || len(ids) > last-first+1 {
		return report{}, errors.New("usage: civic-weather-audit -store DIR -from YYYY -through YYYY SNAPSHOT_ID ... (maximum ten years)")
	}
	r := report{Schema: "dispensari-coverage/v1", Zone: weather.PortAdapter.Zone, Sources: map[int]source{}, Rule: "Six usable UTC interval-end readings per variable per elapsed hour. Complete requires both. Wet and dry use available precipitation only. No validation flags. Coverage is null for unavailable sources or rejected months."}
	for year := first; year <= last; year++ {
		for i := 1; i <= 12; i++ {
			name := fmt.Sprintf("%04d-%02d", year, i)
			start, end, err := snapshot.Month(name, r.Zone)
			if err != nil {
				return report{}, err
			}
			r.Months = append(r.Months, month{Name: name, Expected: int(end.Sub(start) / time.Hour), State: "missing_snapshot"})
		}
	}
	for _, id := range ids {
		if err := r.year(root, id, first, last); err != nil {
			return report{}, err
		}
	}
	return r, nil
}

func main() {
	root := flag.String("store", "", "private local store")
	first := flag.Int("from", 0, "first local year (inclusive)")
	last := flag.Int("through", 0, "last local year (inclusive)")
	flag.Parse()
	out, err := audit(*root, *first, *last, flag.Args())
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
