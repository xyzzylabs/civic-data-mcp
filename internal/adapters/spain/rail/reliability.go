package rail

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type ReliabilityRequest struct {
	ScheduleID       string `json:"schedule_id"`
	From             string `json:"from,omitempty" jsonschema:"Inclusive retrieval time, RFC3339 with offset."`
	Until            string `json:"until,omitempty" jsonschema:"Exclusive retrieval time, RFC3339 with offset."`
	RouteID          string `json:"route_id,omitempty" jsonschema:"Exact static route ID, not a short name."`
	ThresholdSeconds int    `json:"threshold_seconds,omitempty" jsonschema:"Inclusive absolute forecast tolerance in seconds, default 300. Range 1..3600."`
	Offset           int    `json:"offset,omitempty"`
	Limit            int    `json:"limit,omitempty"`
}

// Shares are null when no eligible denominator exists. Scheduled service covers
// full GTFS service dates, including active trips without published stop times.
type ReliabilityCounts struct {
	ScheduledTrips        int      `json:"scheduled_trips"`
	ObservedTrips         int      `json:"observed_trips"`
	ObservedTripShare     *float64 `json:"observed_trip_share"`
	UpdatedTrips          int      `json:"updated_trips"`
	ReportedCancellations int      `json:"reported_cancellations"`
	CancellationShare     *float64 `json:"reported_cancellation_share"`
	SkippedStops          int      `json:"skipped_stops"`
	StoppedAtCalls        int      `json:"stopped_at_calls"`
	ComparableForecasts   int      `json:"comparable_forecasts"`
	HeaderTimedForecasts  int      `json:"header_timed_forecasts"`
	WithinThreshold       int      `json:"within_threshold"`
	Early                 int      `json:"early_beyond_threshold"`
	Late                  int      `json:"late_beyond_threshold"`
	ForecastShare         *float64 `json:"forecast_within_threshold_share"`
	ConflictingCalls      int      `json:"conflicting_calls"`
	TiedCalls             int      `json:"ambiguous_revision_calls"`
	MissingArrivalCalls   int      `json:"missing_arrival_calls"`
	PastCalls             int      `json:"past_event_calls"`
}

type RouteReliability struct {
	ID   string `json:"route_id"`
	Name string `json:"route_short_name"`
	ReliabilityCounts
}

type ReliabilityResult struct {
	Schedule            Edition            `json:"schedule"`
	ThresholdSeconds    int                `json:"threshold_seconds"`
	From                string             `json:"from,omitempty"`
	Until               string             `json:"until,omitempty"`
	RouteID             string             `json:"route_id,omitempty"`
	First               string             `json:"first_fetched_at,omitempty"`
	Last                string             `json:"last_fetched_at,omitempty"`
	Observations        int                `json:"observations"`
	Evidence            string             `json:"observation_ids_sha256"`
	Distinct            int                `json:"distinct_payloads"`
	Stale               int                `json:"stale_payloads"`
	OtherTime           int                `json:"unknown_or_future_payloads"`
	ExcludedTimeRows    int                `json:"excluded_observation_time_rows"`
	UnlinkedTripRows    int                `json:"unlinked_trip_rows"`
	UnlinkedStopRows    int                `json:"unlinked_stop_rows"`
	UnlinkedSkippedRows int                `json:"unlinked_skipped_rows"`
	ServiceDates        []string           `json:"service_dates"`
	Summary             ReliabilityCounts  `json:"summary"`
	Routes              []RouteReliability `json:"routes"`
	Page
	Note string `json:"note"`
}

type runKey struct{ date, id string }

type tripReports struct {
	route             string
	updated, canceled bool
	withdrawn         int64 // A later withdrawal invalidates prior forecasts for every call.
	calls             map[int]*callReports
}

type forecast struct {
	at     int64
	header bool
	status string
	delta  int64
}

type callReports struct {
	stopped, skipped bool
	latest           forecast
}

// Keep one revision per scheduled call. An equally recent, incompatible
// prediction cannot be resolved by iteration order or the capture digest.
func (c *callReports) update(f forecast) {
	if f.at > c.latest.at {
		c.latest = f
		return
	}
	if f.at == c.latest.at {
		c.latest.header = c.latest.header || f.header
		if c.latest.delta != f.delta || c.latest.status != f.status {
			c.latest.status = "tie"
		}
	}
}

func (r *ReliabilityResult) accept(s *Schedule, trips map[runKey]*tripReports, feed portals.Result) {
	info := feed.Realtime
	fetched, _ := time.Parse(time.RFC3339, info.FetchedAt)
	header, _ := time.Parse(time.RFC3339, info.Timestamp)
	for _, row := range feed.Rows {
		observed, err := time.Parse(time.RFC3339, str(row, "timestamp"))
		// Renfe can publish trip predictions without an entity timestamp.
		// A vehicle position always requires its own measurement time.
		headerOnly := row["timestamp"] == nil && info.Kind == "trip_updates"
		if headerOnly {
			observed, err = header, nil
		}
		age := fetched.Unix() - observed.Unix()
		if err != nil || age < 0 || age > int64(info.Threshold) {
			r.ExcludedTimeRows++
			continue
		}
		m, active := s.link(row, info, "")
		if !active {
			r.UnlinkedTripRows++
			continue
		}
		key := runKey{m.Date, str(row, "trip_id")}
		tr := trips[key]
		if tr == nil {
			tr = &tripReports{route: m.RouteID, calls: map[int]*callReports{}}
			trips[key] = tr
		}
		if info.Kind == "trip_updates" {
			tr.updated = true
			rel := str(row, "schedule_relationship")
			if rel == "CANCELED" || rel == "DELETED" {
				tr.canceled = tr.canceled || rel == "CANCELED"
				tr.withdrawn = max(tr.withdrawn, observed.Unix())
				continue
			}
		}
		skipped := str(row, "stop_schedule_relationship") == "SKIPPED"
		if m.Planned == nil {
			r.UnlinkedStopRows++
			if skipped {
				r.UnlinkedSkippedRows++
			}
			continue
		}
		seq := m.Planned.Sequence
		c := tr.calls[seq]
		if c == nil {
			c = &callReports{}
			tr.calls[seq] = c
		}
		if info.Kind == "vehicle_positions" {
			if str(row, "status") == "STOPPED_AT" {
				c.stopped = true
			}
			continue
		}
		f := forecast{at: observed.Unix(), header: headerOnly}
		switch {
		case skipped:
			f.status = "skipped"
			c.skipped = true
		case m.Conflict:
			f.status = "conflict"
		case m.Arrival == nil:
			f.status = "missing"
		default:
			arrival, _ := time.Parse(time.RFC3339, str(row, "arrival_time"))
			if !arrival.After(fetched) {
				f.status = "past"
			} else {
				f.status = "forecast"
				f.delta = *m.Arrival
			}
		}
		c.update(f)
	}
}

func (c *ReliabilityCounts) add(t *tripReports, threshold int64) {
	c.ObservedTrips++
	if t.updated {
		c.UpdatedTrips++
	}
	if t.canceled {
		c.ReportedCancellations++
	}
	for _, call := range t.calls {
		if call.stopped {
			c.StoppedAtCalls++
		}
		if call.skipped {
			c.SkippedStops++
		}
		f := call.latest
		if f.at <= t.withdrawn {
			continue
		}
		switch f.status {
		case "conflict":
			c.ConflictingCalls++
		case "tie":
			c.TiedCalls++
		case "missing":
			c.MissingArrivalCalls++
		case "past":
			c.PastCalls++
		case "forecast":
			c.ComparableForecasts++
			if f.header {
				c.HeaderTimedForecasts++
			}
			switch {
			case f.delta > threshold:
				c.Late++
			case f.delta < -threshold:
				c.Early++
			default:
				c.WithinThreshold++
			}
		}
	}
}

func (c *ReliabilityCounts) shares() {
	ratio := func(a, b int) *float64 {
		if b == 0 {
			return nil
		}
		x := float64(a) / float64(b)
		return &x
	}
	c.ObservedTripShare = ratio(c.ObservedTrips, c.ScheduledTrips)
	c.CancellationShare = ratio(c.ReportedCancellations, c.UpdatedTrips)
	c.ForecastShare = ratio(c.WithinThreshold, c.ComparableForecasts)
}

func (r *ReliabilityResult) aggregate(ctx context.Context, s *Schedule, trips map[runKey]*tripReports, q ReliabilityRequest) error {
	days := map[string]bool{}
	for k := range trips {
		days[k.date] = true
	}
	if len(days) > 31 {
		return problem("budget_exceeded", "limit reliability to 31 linked service dates")
	}
	routes := map[string]*RouteReliability{}
	for d := range days {
		r.ServiceDates = append(r.ServiceDates, d)
		active := map[string]bool{}
		for _, t := range s.Trips {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if q.RouteID != "" && t.RouteID != q.RouteID {
				continue
			}
			if _, ok := active[t.ServiceID]; !ok {
				active[t.ServiceID] = s.Active(t.ServiceID, d)
			}
			if !active[t.ServiceID] {
				continue
			}
			if routes[t.RouteID] == nil {
				routes[t.RouteID] = &RouteReliability{ID: t.RouteID, Name: s.Routes[t.RouteID].ShortName}
			}
			routes[t.RouteID].ScheduledTrips++
			r.Summary.ScheduledTrips++
		}
	}
	sort.Strings(r.ServiceDates)
	for _, t := range trips {
		if item := routes[t.route]; item != nil {
			item.add(t, int64(q.ThresholdSeconds))
			r.Summary.add(t, int64(q.ThresholdSeconds))
		}
	}
	r.Summary.shares()
	keys := make([]string, 0, len(routes))
	for k := range routes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if r.include(q.Offset, q.Limit) {
			routes[k].shares()
			r.Routes = append(r.Routes, *routes[k])
		}
	}
	return nil
}

// Reliability describes sampled realtime reports, not operational punctuality.
// An entry is accepted only after complete schedule and capture reconstruction.
func Reliability(ctx context.Context, root string, q ReliabilityRequest) (ReliabilityResult, error) {
	if q.ThresholdSeconds == 0 {
		q.ThresholdSeconds = 300
	}
	if q.ThresholdSeconds < 1 || q.ThresholdSeconds > 3600 {
		return ReliabilityResult{}, invalid("threshold_seconds must be 1..3600")
	}
	if err := pageArgs(q.Offset, &q.Limit); err != nil {
		return ReliabilityResult{}, err
	}
	e, s, err := load(ctx, root, q.ScheduleID)
	if err != nil {
		return ReliabilityResult{}, err
	}
	entries, err := readEntries(ctx, root, HistoryRequest{ScheduleID: e.ID, From: q.From, Until: q.Until})
	if err != nil {
		return ReliabilityResult{}, err
	}
	out := ReliabilityResult{
		Schedule: e, ThresholdSeconds: q.ThresholdSeconds, RouteID: q.RouteID,
		From: q.From, Until: q.Until, Routes: []RouteReliability{}, ServiceDates: []string{},
		Note: "Input counts cover trip and vehicle feeds before route filtering. Scheduled trips cover full linked service dates. " +
			"Observed trips include cancellations. Cancellation share uses trips with updates. Skips and STOPPED_AT count unique reported calls. " +
			"Forecast share uses the latest report per dated trip and stop sequence when it supplies an eligible future arrival. " +
			"The threshold is an inclusive absolute tolerance. Forecasts and stopped reports cannot establish actual arrival times. Missing reports leave service unknown.",
	}
	trips := map[runKey]*tripReports{}
	receipts := []string{}
	seen := map[[2]string]bool{}
	rows := 0
	for _, v := range entries {
		if v.Kind != "vehicle_positions" && v.Kind != "trip_updates" {
			continue
		}
		if ctx.Err() != nil {
			return ReliabilityResult{}, ctx.Err()
		}
		if len(receipts) >= 4096 {
			return ReliabilityResult{}, problem("budget_exceeded", "narrow the retrieval interval to 4096 trip and vehicle observations")
		}
		p, err := portals.FullRT(ctx, root, v.CaptureID)
		if err != nil {
			return ReliabilityResult{}, err
		}
		rows += len(p.Rows)
		if rows > 2000000 {
			return ReliabilityResult{}, problem("budget_exceeded", "narrow the retrieval interval to two million realtime rows")
		}
		a, err := analyze(ctx, e, s, p, MatchRequest{Limit: 1})
		if err != nil {
			return ReliabilityResult{}, err
		}
		expected := observation(a, p.Sources[len(p.Sources)-1].SHA256)
		expected.ID = v.ID
		if !reflect.DeepEqual(expected, v) {
			return ReliabilityResult{}, mismatch()
		}
		if len(receipts) == 0 {
			out.First = v.FetchedAt
		}
		out.Last = v.FetchedAt
		receipts = append(receipts, v.ID)
		// Verify every receipt, including repeats. Evaluate age once at the
		// first retrieval of each distinct payload in the selected window.
		key := [2]string{v.Kind, v.Digest}
		if seen[key] {
			continue
		}
		seen[key] = true
		switch v.Freshness {
		case "stale":
			out.Stale++
		case "within_threshold":
			out.accept(s, trips, p)
		default:
			out.OtherTime++
		}
	}
	b, _ := json.Marshal(receipts)
	out.Evidence = snapshot.Hash(b)
	out.Observations = len(receipts)
	out.Distinct = len(seen)
	if err := out.aggregate(ctx, s, trips, q); err != nil {
		return ReliabilityResult{}, err
	}
	return out, nil
}
