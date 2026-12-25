package spatial

import (
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
)

type Measures struct {
	EmptyShare *float64 `json:"mean_empty_station_share"`
	Bikes      *float64 `json:"mean_bikes"`
	PerStation *float64 `json:"mean_bikes_per_station"`
	LAeq       *float64 `json:"laeq_db"`
	Median     *float64 `json:"median_hourly_laeq_db"`
}

type PeriodSummary struct {
	Window       int `json:"window_hours"`
	Unknown      int `json:"excluded_missing_precipitation_hours"`
	Other        int `json:"excluded_by_filter_hours"`
	Selected     int `json:"selected_hours"`
	Dates        int `json:"selected_dates"`
	BikesHours   int `json:"bikes_hours"`
	StationHours int `json:"fresh_station_hours_with_bikes"`
	NoiseHours   int `json:"noise_hours"`
	Measures
}

type Match struct {
	FirstHours   int      `json:"first_hours"`
	SecondHours  int      `json:"second_hours"`
	Pairs        int      `json:"pairs"`
	StationPairs int      `json:"station_pairs,omitempty"`
	First        *float64 `json:"first"`
	Second       *float64 `json:"second"`
	Difference   *float64 `json:"difference"`
}

type MatchedMeasures struct {
	EmptyShare  Match `json:"empty_station_share"`
	CommonEmpty Match `json:"common_station_empty_share"`
	Bikes       Match `json:"bikes"`
	PerStation  Match `json:"bikes_per_station"`
	Common      Match `json:"common_station_bikes_per_station"`
	LAeq        Match `json:"laeq_db"`
}

type sample struct {
	at    time.Time
	bikes *int
	stock map[string]int
	level *float64
}

func (h sample) emptyShare() float64 {
	n := 0
	for _, bikes := range h.stock {
		if bikes == 0 {
			n++
		}
	}
	return float64(n) / float64(len(h.stock))
}

func (h sample) ratio() float64 { return float64(*h.bikes) / float64(len(h.stock)) }

type periodGroup struct {
	counts PeriodSummary
	hours  []sample
}

func (g *periodGroup) add(h sample, filter string, w *weather.Hour) {
	g.counts.Window++
	if filter != "any" {
		if w == nil || w.PrecipitationMM == nil {
			g.counts.Unknown++
			return
		}
		if (*w.PrecipitationMM > 0) != (filter == "wet") {
			g.counts.Other++
			return
		}
	}
	g.hours = append(g.hours, h)
}

func (g periodGroup) summary() PeriodSummary {
	r := g.counts
	r.Selected = len(g.hours)
	dates := map[int]bool{}
	var bikes, ratios, empty, levels []float64
	for _, h := range g.hours {
		dates[h.at.Day()] = true
		if h.bikes != nil {
			r.StationHours += len(h.stock)
			bikes = append(bikes, float64(*h.bikes))
			ratios = append(ratios, h.ratio())
			empty = append(empty, h.emptyShare())
		}
		if h.level != nil {
			levels = append(levels, *h.level)
		}
	}
	r.Dates, r.BikesHours, r.NoiseHours = len(dates), len(bikes), len(levels)
	if r.BikesHours > 0 {
		r.Bikes = floatPtr(mean(bikes))
		r.PerStation = floatPtr(mean(ratios))
		r.EmptyShare = floatPtr(mean(empty))
	}
	if r.NoiseHours > 0 {
		r.LAeq = floatPtr(noise.EquivalentDB(levels))
		slices.Sort(levels)
		n := len(levels)
		r.Median = floatPtr(levels[(n-1)/2]/2 + levels[n/2]/2)
	}
	return r
}

func floatPtr(x float64) *float64 { return &x }

func mean(v []float64) float64 {
	var sum float64
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}

func delta(a, b *float64) *float64 {
	if a == nil || b == nil {
		return nil
	}
	return floatPtr(*a - *b)
}

func difference(a, b Measures) Measures {
	return Measures{
		Bikes: delta(a.Bikes, b.Bikes), PerStation: delta(a.PerStation, b.PerStation),
		EmptyShare: delta(a.EmptyShare, b.EmptyShare),
		LAeq:       delta(a.LAeq, b.LAeq), Median: delta(a.Median, b.Median),
	}
}

// Keep both sides of each pair. With changing station sets, even the
// first-hour value can depend on which second hour it is paired with.
type paired struct {
	match       Match
	used        map[int64]bool
	left, right []float64
	from        int
	combine     func([]float64) float64
}

func (p *paired) push(a, b float64, at time.Time) {
	if p.used == nil {
		p.used = make(map[int64]bool)
	}
	p.used[at.Unix()] = true
	p.left = append(p.left, a)
	p.right = append(p.right, b)
	p.match.Pairs++
}

// Collapse only the pairs for the current first hour so hours with more
// comparators do not receive extra weight.
func (p *paired) finishHour() {
	if p.from == len(p.left) {
		return
	}
	p.left = append(p.left[:p.from], p.combine(p.left[p.from:]))
	p.right = append(p.right[:p.from], p.combine(p.right[p.from:]))
	p.from++
}

func (p *paired) result() Match {
	r := p.match
	r.FirstHours, r.SecondHours = len(p.left), len(p.used)
	if r.FirstHours > 0 {
		r.First, r.Second = floatPtr(p.combine(p.left)), floatPtr(p.combine(p.right))
		r.Difference = delta(r.First, r.Second)
	}
	return r
}

func matchHours(first, second []sample) MatchedMeasures {
	var slots [7][24][]sample
	for _, h := range second {
		day, hr := h.at.Weekday(), h.at.Hour()
		slots[day][hr] = append(slots[day][hr], h)
	}
	total, ratio, common := paired{combine: mean}, paired{combine: mean}, paired{combine: mean}
	empty, commonEmpty := paired{combine: mean}, paired{combine: mean}
	levels := paired{combine: noise.EquivalentDB}
	for _, a := range first {
		for _, b := range slots[a.at.Weekday()][a.at.Hour()] {
			if a.level != nil && b.level != nil {
				levels.push(*a.level, *b.level, b.at)
			}
			if a.bikes == nil || b.bikes == nil {
				continue
			}
			total.push(float64(*a.bikes), float64(*b.bikes), b.at)
			ratio.push(a.ratio(), b.ratio(), b.at)
			empty.push(a.emptyShare(), b.emptyShare(), b.at)
			var n, x, y, emptyA, emptyB int
			for id, v := range a.stock {
				if w, ok := b.stock[id]; ok {
					n++
					x += v
					y += w
					if v == 0 {
						emptyA++
					}
					if w == 0 {
						emptyB++
					}
				}
			}
			if n > 0 {
				common.match.StationPairs += n
				commonEmpty.match.StationPairs += n
				commonEmpty.push(float64(emptyA)/float64(n), float64(emptyB)/float64(n), b.at)
				common.push(float64(x)/float64(n), float64(y)/float64(n), b.at)
			}
		}
		empty.finishHour()
		commonEmpty.finishHour()
		total.finishHour()
		ratio.finishHour()
		common.finishHour()
		levels.finishHour()
	}
	return MatchedMeasures{
		Bikes: total.result(), PerStation: ratio.result(), Common: common.result(),
		EmptyShare: empty.result(), CommonEmpty: commonEmpty.result(), LAeq: levels.result(),
	}
}
