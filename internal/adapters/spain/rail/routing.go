package rail

import (
	"context"
	"errors"
	"strconv"
)

// RoutingSchedule keeps the verified shared index read-only. Restrictions
// apply to a trip occurrence by stop sequence, including repeated stops.
type RoutingSchedule struct {
	*Schedule
	Edition      Edition
	Restrictions map[*Trip]map[int]Restriction
	Transfers    []Transfer
}

type Restriction struct{ NoPickup, NoDrop bool }
type Transfer struct {
	From, To             string
	Seconds              int
	Blocked, Conditional bool
}

// LoadRouting reuses the timetable reader's digest, archive and calendar
// checks. Only routing needs these additional static GTFS fields.
func LoadRouting(ctx context.Context, root, id string) (*RoutingSchedule, error) {
	e, s, err := load(ctx, root, id)
	if err != nil {
		return nil, err
	}
	data, err := verified(root, archives, e.SHA256, ".zip", maxArchive)
	if err != nil {
		return nil, err
	}
	files, err := openStatic(data)
	if err != nil {
		return nil, mismatch()
	}
	g := &RoutingSchedule{Schedule: s, Edition: e, Restrictions: map[*Trip]map[int]Restriction{}}
	unsupported := errors.New("unsupported routing field")
	restricted := 0
	err = files.scan(ctx, "stop_times.txt", "trip_id stop_sequence", 4000000, func(r staticRow) error {
		// Only regular, timed boarding and alighting. No interpolation or
		// assumptions about advance arrangements at these stops.
		limited := func(s string) bool { return s != "" && s != "0" }
		approx := r.get("timepoint") != "" && r.get("timepoint") != "1" || r.get("start_pickup_drop_off_window") != "" || r.get("end_pickup_drop_off_window") != ""
		pick := approx || limited(r.get("pickup_type")) || r.get("pickup_booking_rule_id") != ""
		drop := approx || limited(r.get("drop_off_type")) || r.get("drop_off_booking_rule_id") != ""
		if !pick && !drop {
			return nil
		}
		restricted++
		if restricted > 500000 {
			return unsupported
		}
		t := s.Trips[r.get("trip_id")]
		seq, e := strconv.Atoi(r.get("stop_sequence"))
		if t == nil || e != nil {
			return unsupported
		}
		if g.Restrictions[t] == nil {
			g.Restrictions[t] = map[int]Restriction{}
		}
		g.Restrictions[t][seq] = Restriction{pick, drop}
		return nil
	})
	if err == nil && files["transfers.txt"] != nil {
		err = files.scan(ctx, "transfers.txt", "from_stop_id to_stop_id transfer_type", 100000, func(r staticRow) error {
			f, to := r.get("from_stop_id"), r.get("to_stop_id")
			if _, ok := s.Stops[f]; !ok {
				return unsupported
			}
			if _, ok := s.Stops[to]; !ok {
				return unsupported
			}
			tr := Transfer{From: f, To: to}
			for _, field := range []string{"from_trip_id", "to_trip_id", "from_route_id", "to_route_id"} {
				tr.Conditional = tr.Conditional || r.get(field) != ""
			}
			switch r.get("transfer_type") {
			case "", "0", "1": // Keep a conservative change buffer even on timed connections.
			case "2":
				n, e := strconv.Atoi(r.get("min_transfer_time"))
				if e != nil || n < 0 || n > 86400 {
					return unsupported
				}
				tr.Seconds = n
			case "3":
				tr.Blocked = true
			default:
				return unsupported // Includes linked trips and in-seat transfers.
			}
			g.Transfers = append(g.Transfers, tr)
			return nil
		})
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, problem("unsupported_schedule", "invalid, unsupported or excessive stop restrictions or transfers")
	}
	return g, nil
}
