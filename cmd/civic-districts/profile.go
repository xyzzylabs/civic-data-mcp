package main

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/research"
)

type counts struct {
	cells, noiseReported, bikeReported, reported     int
	noiseUsable, bikeUsable, joint, empty            int
	noiseFresh, bikeFresh, noiseUnknown, bikeUnknown int
}

func (c *counts) add(x counts) {
	c.cells += x.cells
	c.noiseReported += x.noiseReported
	c.bikeReported += x.bikeReported
	c.reported += x.reported
	c.noiseUsable += x.noiseUsable
	c.bikeUsable += x.bikeUsable
	c.joint += x.joint
	c.empty += x.empty
	c.noiseFresh += x.noiseFresh
	c.bikeFresh += x.bikeFresh
	c.noiseUnknown += x.noiseUnknown
	c.bikeUnknown += x.bikeUnknown
}

func (c counts) fields() []string {
	return []string{strconv.Itoa(c.cells), strconv.Itoa(c.noiseReported), strconv.Itoa(c.bikeReported), strconv.Itoa(c.reported),
		strconv.Itoa(c.noiseUsable), strconv.Itoa(c.bikeUsable), strconv.Itoa(c.joint), strconv.Itoa(c.empty)}
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

type channel struct{ reported, fresh, usable, unknown bool }

func status(fields []string) (channel, error) {
	n, e1 := strconv.Atoi(fields[0])
	f, e2 := strconv.Atoi(fields[1])
	u, e3 := strconv.Atoi(fields[2])
	if e1 != nil || e2 != nil || e3 != nil || u < 0 || u > f || f > n || (u == 0) != (fields[6] == "") || (fields[4] == "") != (fields[5] != "") {
		return channel{}, errors.New("invalid panel counts or unknown mask")
	}
	return channel{n > 0, f > 0, u > 0, fields[5] != ""}, nil
}

func (c *counts) observe(row []string) (bool, error) {
	noise, e := status(row[6:14])
	if e != nil {
		return false, e
	}
	bike, e := status(row[14:22])
	if e != nil {
		return false, e
	}
	c.cells++
	c.noiseReported += bit(noise.reported)
	c.bikeReported += bit(bike.reported)
	c.reported += bit(noise.reported && bike.reported)
	c.noiseUsable += bit(noise.usable)
	c.bikeUsable += bit(bike.usable)
	c.joint += bit(noise.usable && bike.usable)
	c.empty += bit(!noise.reported && !bike.reported)
	c.noiseFresh += bit(noise.fresh)
	c.bikeFresh += bit(bike.fresh)
	c.noiseUnknown += bit(noise.unknown)
	c.bikeUnknown += bit(bike.unknown)
	return noise.usable && bike.usable, nil
}

type period struct {
	name   string
	lo, hi int
}

func periods(d research.Dataset) []period {
	var out, years []period
	offset := 0
	for _, m := range d.Months {
		end := offset + m.Hours
		out = append(out, period{m.Month, offset, end})
		year := m.Month[:4]
		if len(years) == 0 || years[len(years)-1].name != year {
			years = append(years, period{year, offset, end})
		} else {
			years[len(years)-1].hi = end
		}
		offset = end
	}
	return append(append(out, years...), period{"all", 0, offset})
}

func (a *audit) profiles(d research.Dataset) [][]string {
	var rows [][]string
	for _, p := range periods(d) {
		for i, r := range a.regions {
			var total counts
			var noise, bike, joint, longest, gap int
			for _, h := range a.hours[p.lo:p.hi] {
				c := h.byDistrict[i]
				total.add(c)
				noise += bit(c.noiseReported > 0)
				bike += bit(c.bikeReported > 0)
				if c.joint > 0 {
					joint++
					gap = 0
				} else {
					gap++
					longest = max(gap, longest)
				}
			}
			row := []string{p.name, r.code, r.name, strconv.Itoa(r.cells), strconv.Itoa(p.hi - p.lo)}
			row = append(row, total.fields()...)
			row = append(row, strconv.Itoa(joint), strconv.Itoa(noise), strconv.Itoa(bike),
				fmt.Sprintf("%.6f", 100*float64(total.joint)/float64(total.cells)),
				strconv.Itoa(longest), strconv.Itoa(total.noiseFresh), strconv.Itoa(total.bikeFresh),
				strconv.Itoa(total.noiseUnknown), strconv.Itoa(total.bikeUnknown))
			rows = append(rows, row)
		}
	}
	return rows
}

// Resolve contiguous runs across local month and year boundaries. Only
// elapsed UTC hours matter, including the repeated local hour in October.
func (a *audit) gaps() [][]string {
	var rows [][]string
	stamp := func(i int) string { return a.start.Add(time.Duration(i) * time.Hour).UTC().Format(time.RFC3339) }
	for i, r := range a.regions {
		for _, rule := range []struct {
			kind   string
			absent func(counts) bool
		}{
			{"no_noise_reports", func(c counts) bool { return c.noiseReported == 0 }},
			{"no_bicing_reports", func(c counts) bool { return c.bikeReported == 0 }},
			{"no_joint_usable_cell", func(c counts) bool { return c.joint == 0 }},
		} {
			for j := 0; j < len(a.hours); {
				if !rule.absent(a.hours[j].byDistrict[i]) {
					j++
					continue
				}
				start := j
				for j < len(a.hours) && rule.absent(a.hours[j].byDistrict[i]) {
					j++
				}
				rows = append(rows, []string{r.code, rule.kind, stamp(start), stamp(j), strconv.Itoa(j - start)})
			}
		}
	}
	return rows
}
