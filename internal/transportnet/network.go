package transportnet

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/rail"
)

type Leg struct {
	ServiceDate   string `json:"service_date"`
	Trip          string `json:"trip_id"`
	RouteID       string `json:"route_id"`
	Route         string `json:"route_name"`
	From          string `json:"from_stop_id"`
	To            string `json:"to_stop_id"`
	FromName      string `json:"from_name"`
	ToName        string `json:"to_name"`
	FromSeq       int    `json:"from_sequence"`
	ToSeq         int    `json:"to_sequence"`
	GTFSDeparture string `json:"departure_time"`
	GTFSArrival   string `json:"arrival_time"`
	Departure     string `json:"departure"`
	Arrival       string `json:"arrival"`
	TransferFrom  string `json:"transfer_from_station_id,omitempty"`
	ChangeSeconds int    `json:"transfer_seconds"`
	WaitSeconds   int    `json:"wait_seconds"`
	RideSeconds   int    `json:"ride_seconds"`
}

type ride struct {
	id, day string
	trip    *rail.Trip
	shift   int // seconds from the query instant to this service day's origin
}

type path struct {
	station    string
	sec, rides int
	prev       *path
	train      *ride
	from, to   rail.StopTime
	change     int
}
type ready struct {
	prev *path
	sec  int
}
type network struct {
	Summary
	graph   *rail.RoutingSchedule
	station map[string]string
	best    map[string]*path
	at      time.Time
}

func (g *network) instant(sec int) string {
	return g.at.Add(time.Duration(sec) * time.Second).Format(time.RFC3339)
}
func gtfsClock(sec int) string { return fmt.Sprintf("%02d:%02d:%02d", sec/3600, sec/60%60, sec%60) }

func route(ctx context.Context, root string, q RouteQuery) (Result[RouteQuery, Leg], error) {
	var out Result[RouteQuery, Leg]
	g, err := start(ctx, root, &q.Query)
	if err != nil {
		return out, err
	}
	to := g.station[q.Destination]
	if to == "" {
		return out, invalid("unknown destination_stop_id in this edition")
	}
	out.Summary, out.Request, out.Destination, out.Rows = g.Summary, q, to, []Leg{}
	p := g.best[to]
	if p == nil {
		out.Status = "no_route_in_budget"
		return finish(out)
	}
	out.Status = "reached"
	out.Elapsed = &p.sec
	out.Arrival = g.instant(p.sec)
	for ; p.prev != nil; p = p.prev {
		tr := p.train
		r := g.graph.Routes[tr.trip.RouteID]
		routeName := r.ShortName
		if routeName == "" {
			routeName = r.LongName
		}
		dep := tr.shift + p.from.Departure
		leg := Leg{ServiceDate: tr.day, Trip: tr.id, RouteID: tr.trip.RouteID, Route: routeName,
			From: p.from.StopID, To: p.to.StopID, FromSeq: p.from.Sequence, ToSeq: p.to.Sequence,
			FromName: g.graph.Stops[p.from.StopID].Name, ToName: g.graph.Stops[p.to.StopID].Name,
			GTFSDeparture: gtfsClock(p.from.Departure), GTFSArrival: gtfsClock(p.to.Arrival), Departure: g.instant(dep), Arrival: g.instant(p.sec),
			ChangeSeconds: p.change, WaitSeconds: dep - p.prev.sec - p.change, RideSeconds: p.sec - dep}
		if p.prev.rides > 0 {
			leg.TransferFrom = p.prev.station
		}
		out.Rows = append(out.Rows, leg)
	}
	slices.Reverse(out.Rows)
	return finish(out)
}

// Service clocks can run as late as 99:59:59. Include preceding instances
// and next-day connections. Noon minus twelve elapsed hours also works when
// the offset changes. Negative shifts preserve departures from earlier days.
func (g *network) instances(ctx context.Context, limit int) ([]ride, error) {
	s := g.graph
	keys := slices.Sorted(maps.Keys(s.Trips))
	var result []ride
	count := 0
	for n := -5; n <= 1; n++ {
		day := g.at.AddDate(0, 0, n)
		date := day.Format("20060102")
		zero := time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, g.at.Location()).Add(-12 * time.Hour)
		shift := int(zero.Unix() - g.at.Unix())
		if date < s.StartDate || date > s.EndDate || shift > limit || shift+100*3600 <= 0 {
			continue
		}
		g.ActiveDates = append(g.ActiveDates, date)
		active := make(map[string]bool)
		for _, id := range keys {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			tr := s.Trips[id]
			on, ok := active[tr.ServiceID]
			if !ok {
				on = s.Active(tr.ServiceID, date)
				active[tr.ServiceID] = on
			}
			if !on {
				continue
			}
			times := tr.Times
			if len(times) == 0 {
				g.Missing++
				continue
			}
			first, last := times[0].Departure, times[len(times)-1].Arrival
			if first >= 0 && first+shift > limit || last >= 0 && last+shift < 0 {
				continue
			}
			count += len(times)
			if count > 8000000 || len(result) >= 500000 {
				return nil, budget()
			}
			result = append(result, ride{id, date, tr, shift})
		}
	}
	return result, nil
}

type change struct{ from, to string }
type rule struct {
	minimum int
	blocked bool
}

// A station label cannot represent individual arriving route privileges.
// Take the strictest applicable buffer or prohibition at the station pair.
// Allow interstation changes only for explicit, unconditional timed links.
func (g *network) rules() map[change]rule {
	rules := make(map[change]rule)
	for _, t := range g.graph.Transfers {
		c := change{g.station[t.From], g.station[t.To]}
		r := rules[c]
		r.blocked = r.blocked || t.Blocked || c.from != c.to && (t.Seconds <= 0 || t.Conditional)
		r.minimum = max(r.minimum, t.Seconds)
		rules[c] = r
	}
	return rules
}

func (g *network) changes(rules map[change]rule, buffer int) map[string]ready {
	options := make(map[string]ready, len(g.best))
	offer := func(c change, r rule) {
		p := g.best[c.from]
		if p == nil || p.rides == 0 || r.blocked {
			return
		}
		sec := p.sec + max(r.minimum, buffer)
		old, ok := options[c.to]
		if !ok || sec < old.sec || sec == old.sec && (p.rides < old.prev.rides || p.rides == old.prev.rides && p.station < old.prev.station) {
			options[c.to] = ready{p, sec}
		}
	}
	for id := range g.best {
		c := change{id, id}
		offer(c, rules[c])
	}
	for c, r := range rules {
		if c.from != c.to {
			offer(c, r)
		}
	}
	return options
}

func solve(ctx context.Context, s *rail.RoutingSchedule, q Query, at time.Time) (*network, error) {
	zone, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return nil, invalid("unsupported agency timezone")
	}
	at = at.In(zone)
	date := at.Format("20060102")
	if at.Year() < 1 || at.Year() > 9999 || date < s.StartDate {
		return nil, invalid("departure date outside the local schedule calendar")
	}
	g := &network{graph: s, at: at, station: map[string]string{}, best: map[string]*path{}}
	for id := range s.Stops {
		st := id
		for s.Stops[st].ParentID != "" {
			st = s.Stops[st].ParentID
		}
		g.station[id] = st
	}
	from := g.station[q.OriginID]
	if from == "" {
		return nil, invalid("unknown origin_stop_id in this edition")
	}
	limit := q.Budget * 60
	g.Summary = Summary{
		Version: "transit/v1", Status: "computed", Schedule: s.Edition, Origin: from, Deadline: g.instant(limit), ActiveDates: []string{},
		Rules: []string{
			"One scheduled edition. No live conditions, fares, platform access, street network or step-free guarantees. No match cannot establish absence of service.",
			"Platforms share a station. Start ready to board. Use regular timed boarding and alighting only. No interpolation. Keep the strictest transfer minimum or prohibition by station pair. Only unconditional, explicitly timed transfers can link different stations.",
			"Elapsed time includes waiting and changes. Service days use agency noon minus twelve elapsed hours. Calendar bounds can contain gaps. Missing trips may prevent a match.",
		},
	}
	if g.Deadline[:10] != at.Format("2006-01-02") && date == s.EndDate {
		g.Rules = append(g.Rules, "The window crosses the calendar end. Only trips from the selected edition are included.")
	}
	instances, err := g.instances(ctx, limit)
	if err != nil {
		return nil, err
	}
	if date > s.EndDate {
		// The last service date may still have after-midnight departures.
		// Do not turn arbitrary dates beyond this edition into empty networks.
		spill := slices.ContainsFunc(instances, func(t ride) bool {
			for _, st := range t.trip.Times {
				if st.Departure >= 0 && t.shift+st.Departure >= 0 && t.shift+st.Departure <= limit && !s.Restrictions[t.trip][st.Sequence].NoPickup {
					return true
				}
			}
			return false
		})
		if !spill {
			return nil, invalid("departure date outside the local schedule calendar")
		}
		g.Rules = append(g.Rules, "After the last service date, only continuing journeys are represented.")
	}
	rules := g.rules()
	g.best[from] = &path{station: from}
	options := map[string]ready{from: {prev: g.best[from]}}
	// Each round can board one more vehicle. Read previous-round labels only,
	// so trip order cannot create impossible same-round transfers.
	for round := 0; round <= *q.Transfers; round++ {
		changed := false
		for i := range instances {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			train := &instances[i]
			restrictions := s.Restrictions[train.trip]
			var boarded ready
			var board rail.StopTime
			for _, st := range train.trip.Times {
				id := g.station[st.StopID]
				r := restrictions[st.Sequence]
				if boarded.prev != nil {
					if st.Arrival < 0 || r.NoDrop {
						continue
					}
					sec := train.shift + st.Arrival
					if sec > limit {
						break
					}
					prev := boarded.prev
					old := g.best[id]
					if old == nil || sec < old.sec || sec == old.sec && prev.rides+1 < old.rides {
						g.best[id] = &path{station: id, sec: sec, rides: prev.rides + 1, prev: prev, train: train, from: board, to: st, change: boarded.sec - prev.sec}
						changed = true
					}
					continue
				}
				if st.Departure < 0 || r.NoPickup {
					continue
				}
				dep := train.shift + st.Departure
				if dep > limit {
					break
				}
				if access, ok := options[id]; ok && access.sec <= dep {
					boarded, board = access, st
				}
			}
		}
		if !changed || round == *q.Transfers {
			break
		}
		options = g.changes(rules, 60*q.Change)
	}
	g.Reachable = len(g.best)
	for id := range g.best {
		if s.Stops[id].Lat == nil {
			g.Unlocated++
		}
	}
	return g, ctx.Err()
}
