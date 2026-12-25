package weather

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	PortStation     = "dispensari"
	PortSuffix      = "_01-dispensari_opd_10m.csv"
	PortRollingFile = "01-dispensari_opd_10m_hist.csv"
	portRollingID   = "5ee51163-c18d-4888-9bf8-20a9ffdc4af0"
	PortVersion     = "dispensari-hourly/v1"
	portHeader      = "TIMESTAMP,RECORD,VV_S_WVT,DV_D1_WVT,VV10m3Seg_Max,DV10m3Seg_SMM,PRE_Avg,TEM_Avg,HUM_Avg,RAD_Avg,PLU_Tot"
	portDataset     = "https://opendata.portdebarcelona.cat/dataset/" + catalog.PortID
	portDescription = "https://opendata.portdebarcelona.cat/es/dataset/estacio-meteorolgica-dispensari-bosch-i-alsina/resource/"
)

var PortAdapter = snapshot.Adapter{Zone: "Europe/Madrid", Describe: describePort, Read: readPort}
var resourceID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func describePort(pin snapshot.Pin, start time.Time) (snapshot.Manifest, error) {
	rolling := pin.File == PortRollingFile
	if !rolling && pin.File != start.Format("2006")+PortSuffix {
		return snapshot.Manifest{}, fail("unsupported_edition", "expected the Dispensari annual or rolling three-day ten-minute CSV")
	}
	m := snapshot.Manifest{
		Publisher: catalog.PortPublisher, DatasetID: catalog.PortID, Member: pin.File, Columns: portHeader,
		Encoding: "UTF-8", Parser: "dispensari-csv/v1", Transform: PortVersion,
		Measurement: "Dispensari 01. TEM_Avg (°C) and PLU_Tot (mm) over ten minutes. UTC labels interpreted as interval ends. No row-level validation flag.",
		IndexSchema: "Elapsed hours with separate availability for six temperature means and six precipitation totals. No imputation.",
		Rights:      "Autoritat Portuària de Barcelona, CC BY-SA 4.0 (https://creativecommons.org/licenses/by-sa/4.0/). Hourly aggregates derived from the ten-minute CSV.",
		Excluded:    &snapshot.Excluded{}, FinalURL: "unknown",
	}
	if rolling {
		m.Parser = "dispensari-three-day-csv/v1"
	}
	if pin.Synthetic {
		m.Publisher = "Synthetic fixture"
		m.DatasetID = "synthetic-dispensari"
		m.DistributionID = "synthetic"
		m.FinalURL = "not applicable"
		m.Rights = "Generated test inputs only."
		pin.URL, pin.Catalogue = "", ""
	} else {
		id, ok := strings.CutPrefix(pin.URL, portDataset+"/resource/")
		id, ends := strings.CutSuffix(id, "/download/"+pin.File)
		if !ok || !ends || !resourceID.MatchString(id) || rolling != (id == portRollingID) || (pin.Catalogue != "" && pin.Catalogue != portDescription+id) {
			return m, fail("unsupported_edition", "expected the Port of Barcelona Dispensari resource and matching catalogue entry")
		}
		m.DistributionID = id
	}
	m.Input = pin
	return m, nil
}

// Accumulate thousandths in integers so the order of records cannot affect
// the last decimal place of a sum or the evidence digest.
type portMeasure struct {
	sum      int64
	coverage Coverage
}

func (v *portMeasure) add(raw string, rain bool) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "NA" || s == "NAN" {
		v.coverage.MissingValue++
		return
	}
	whole, frac, _ := strings.Cut(s, ".")
	if !decimal.MatchString(s) || len(frac) > 3 {
		v.coverage.InvalidValue++
		return
	}
	n, err := strconv.ParseInt(whole+frac+strings.Repeat("0", 3-len(frac)), 10, 32)
	if err != nil || rain && n < 0 {
		v.coverage.InvalidValue++
		return
	}
	v.coverage.UsableUnflagged++
	v.sum += n
}
func (v portMeasure) finish(divisor float64) (*float64, Coverage) {
	c := v.coverage
	c.Absent = 6 - c.UsableUnflagged - c.MissingValue - c.InvalidValue
	if c.UsableUnflagged != 6 {
		return nil, c
	}
	result := float64(v.sum) / divisor
	return &result, c
}

type portBin struct {
	seen       [6]bool
	temp, rain portMeasure
}

// UTC reading labels denote the end under this profile's documented
// assumption. The sample stamped 11:00 belongs to the hour starting 10:00.
// A ten-minute label outside the target grid cannot enter a partial sum.
func readPort(f *os.File, m *snapshot.Manifest, start, end time.Time) (any, error) {
	if m.Bytes > 8<<20 {
		return nil, fail("budget_exceeded", "Dispensari CSV exceeds 8 MiB")
	}
	m.CSVBytes = m.Bytes
	lines := bufio.NewScanner(io.NewSectionReader(f, 0, m.Bytes))
	lines.Buffer(make([]byte, 4096), 4096)
	bins := make([]portBin, int(end.Sub(start)/time.Hour))
	var first, last time.Time
	rolling := m.Input.File == PortRollingFile
	var earliest, latest time.Time
	var header bool
	// Reset the bounded CSV input per physical line. A broken quoted field
	// cannot absorb the rest of the file.
	var input bytes.Reader
	line := bufio.NewReader(&input)
	reader := csv.NewReader(line)
	reader.FieldsPerRecord = 11
	reader.ReuseRecord = true
	for lines.Scan() {
		b := lines.Bytes()
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return nil, fail("unsupported_format", "expected UTF-8 port CSV")
		}
		if !header {
			b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
		}
		input.Reset(b)
		line.Reset(&input)
		row, err := reader.Read()
		if err != nil {
			return nil, fail("schema_changed", "invalid Dispensari CSV record")
		}
		if !header {
			if strings.Join(row, ",") != portHeader {
				return nil, fail("schema_changed", "unexpected Dispensari header")
			}
			header = true
			continue
		}
		m.Clock.Total++
		if m.Clock.Total > 60000 {
			return nil, fail("budget_exceeded", "too many Dispensari records")
		}
		label, err := time.Parse(time.DateTime, row[0])
		if err != nil || len(row[0]) != 19 || !rolling && label.Year() != start.Year() {
			return nil, fail("schema_changed", "expected a UTC reading time in the file coverage")
		}
		// A rolling resource may legitimately cross a month or year boundary.
		// Retain the same end-labelled interval and partial-hour rules.
		if rolling {
			if earliest.IsZero() || label.Before(earliest) {
				earliest = label
			}
			if latest.IsZero() || label.After(latest) {
				latest = label
			}
			if m.Clock.Total > 433 || latest.Sub(earliest) > 72*time.Hour || label.Minute()%10 != 0 || label.Second() != 0 {
				return nil, fail("schema_changed", "expected a rolling three-day Dispensari ten-minute series")
			}
		}
		// The annual file can contain commissioning records at other cadences.
		// Do not validate cadence outside the selected month or round off-grid times.
		if !label.After(start) || label.After(end) {
			m.Excluded.OutsideMonth++
			continue
		}
		if label.Minute()%10 != 0 || label.Second() != 0 {
			return nil, fail("schema_changed", "expected ten-minute Dispensari times within the month")
		}
		pos := int(label.Sub(start)/(10*time.Minute)) - 1
		bin := &bins[pos/6]
		if bin.seen[pos%6] {
			return nil, fail("ambiguous_edition", "duplicate Dispensari timestamp")
		}
		bin.seen[pos%6] = true
		if first.IsZero() || label.Before(first) {
			first = label
		}
		if label.After(last) {
			last = label
		}
		prevT, prevP := bin.temp.coverage, bin.rain.coverage
		bin.temp.add(row[7], false)
		bin.rain.add(row[10], true)
		t, p := bin.temp.coverage, bin.rain.coverage
		switch {
		case t.InvalidValue > prevT.InvalidValue || p.InvalidValue > prevP.InvalidValue:
			m.Counts.InvalidValue++
		case t.MissingValue > prevT.MissingValue || p.MissingValue > prevP.MissingValue:
			m.Counts.MissingValue++
		default:
			m.Counts.Rows++
		}
	}
	if lines.Err() != nil {
		return nil, fail("unsupported_format", "cannot read bounded Dispensari lines")
	}
	if !header {
		return nil, fail("schema_changed", "missing Dispensari header")
	}
	if first.IsZero() {
		return nil, fail("outside_coverage", "no Dispensari rows in this month")
	}
	m.ObservedFirstUTC = first.Format(time.RFC3339)
	m.ObservedLastUTC = last.Format(time.RFC3339)
	hours := make([]Hour, len(bins))
	for i, bin := range bins {
		hours[i].TemperatureC, hours[i].TemperatureCoverage = bin.temp.finish(6000)
		hours[i].PrecipitationMM, hours[i].PrecipitationCoverage = bin.rain.finish(1000)
	}
	return hours, nil
}

type PortIndex struct {
	start time.Time
	hours []Hour
}

func DecodePort(m snapshot.Manifest, b []byte) (*PortIndex, error) {
	if m.Transform != PortVersion || m.Timezone != PortAdapter.Zone {
		return nil, fail("unsupported_edition", "expected a Dispensari snapshot")
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return nil, err
	}
	var hours []Hour
	if json.Unmarshal(b, &hours) != nil || len(hours) != int(end.Sub(start)/time.Hour) {
		return nil, fail("schema_changed", "invalid Dispensari hours")
	}
	for _, h := range hours {
		if !portConsistent(h.TemperatureC, h.TemperatureCoverage) || !portConsistent(h.PrecipitationMM, h.PrecipitationCoverage) || h.PrecipitationMM != nil && *h.PrecipitationMM < 0 {
			return nil, fail("schema_changed", "inconsistent Dispensari coverage")
		}
	}
	return &PortIndex{start, hours}, nil
}

func portConsistent(value *float64, c Coverage) bool {
	return c.Valid == 0 && c.MissingFlag == 0 && c.RejectedFlag == 0 &&
		c.UsableUnflagged >= 0 && c.Absent >= 0 && c.MissingValue >= 0 && c.InvalidValue >= 0 &&
		c.UsableUnflagged+c.Absent+c.MissingValue+c.InvalidValue == 6 &&
		(value != nil) == (c.UsableUnflagged == 6)
}

func (p *PortIndex) At(at time.Time) Hour {
	if !at.Before(p.start) {
		i := int(at.Sub(p.start) / time.Hour)
		if i < len(p.hours) {
			return p.hours[i]
		}
	}
	return Hour{TemperatureCoverage: Coverage{Absent: 6}, PrecipitationCoverage: Coverage{Absent: 6}}
}
