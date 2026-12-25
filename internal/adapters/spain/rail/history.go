package rail

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type Collection struct {
	ScheduleIDs []string `json:"schedule_ids" jsonschema:"One local edition per service. Renfe alerts are captured once per poll."`
}
type Entry struct {
	ID                string  `json:"observation_id,omitempty"`
	Source            string  `json:"source"`
	Kind              string  `json:"kind"`
	ScheduleID        string  `json:"schedule_id"`
	CaptureID         string  `json:"capture_id"`
	Digest            string  `json:"feed_sha256"`
	FetchedAt         string  `json:"fetched_at"`
	Published         string  `json:"feed_timestamp,omitempty"`
	Freshness         string  `json:"feed_freshness"`
	PublisherWarnings int     `json:"publisher_warnings,omitempty"`
	Summary           Summary `json:"summary"`
}
type Failure struct {
	Source string `json:"source"`
	Kind   string `json:"kind"`
	Code   string `json:"code"`
}
type Batch struct {
	Entries  []Entry   `json:"entries"`
	Failures []Failure `json:"failures"`
}

type IndexRequest struct {
	ScheduleID string `json:"schedule_id"`
	CaptureID  string `json:"capture_id"`
}

func observe(ctx context.Context, root string, q IndexRequest) (Entry, error) {
	p, err := portals.FullRT(ctx, root, q.CaptureID)
	if err != nil {
		return Entry{}, err
	}
	e, s, err := load(ctx, root, q.ScheduleID)
	if err != nil {
		return Entry{}, err
	}
	a, err := analyze(ctx, e, s, p, MatchRequest{Limit: 1})
	if err != nil {
		return Entry{}, err
	}
	entry := observation(a, p.Sources[len(p.Sources)-1].SHA256)
	b, err := json.Marshal(entry)
	if err != nil {
		return Entry{}, diskErr()
	}
	entry.ID, err = put(root, observations, ".json", b)
	return entry, err
}

func observation(a Matches, digest string) Entry {
	return Entry{Source: a.Schedule.Source.Key, Kind: a.Feed.Kind, ScheduleID: a.Schedule.ID, CaptureID: a.CaptureID, Digest: digest, FetchedAt: a.Feed.FetchedAt, Published: a.Feed.Timestamp, Freshness: a.Feed.Freshness, PublisherWarnings: a.Feed.PublisherWarnings, Summary: a.Summary}
}

// Index is an offline operator action. Repeating it on the same pair creates
// no duplicate observation. No private paths are accepted over MCP.
func Index(root string, q IndexRequest) (Entry, error) {
	return observe(context.Background(), root, q)
}

type captureFunc func(context.Context, string, portals.Request) (portals.Result, error)

func Collector(capture captureFunc) func(context.Context, string, Collection) (Batch, error) {
	return func(ctx context.Context, root string, q Collection) (Batch, error) {
		if len(q.ScheduleIDs) < 1 || len(q.ScheduleIDs) > len(registry) {
			return Batch{}, invalid("choose one to three schedule IDs")
		}
		selected := map[string]Edition{}
		for _, id := range q.ScheduleIDs {
			e, _, err := load(ctx, root, id)
			if err != nil {
				return Batch{}, err
			}
			if _, exists := selected[e.Source.Key]; exists {
				return Batch{}, invalid("only one schedule edition per service per poll")
			}
			selected[e.Source.Key] = e
		}
		batch := Batch{Entries: []Entry{}, Failures: []Failure{}}
		dir, _ := portals.ListRT("", struct{}{})
		for _, feed := range dir.Feeds {
			if ctx.Err() != nil {
				return Batch{}, ctx.Err()
			}
			var with Edition
			for _, src := range registry {
				e, ok := selected[src.Key]
				if ok && src.Portal == feed.Portal && (src.Service == feed.Service || feed.Service == "Renfe") {
					with = e
					break
				}
			}
			if with.ID == "" {
				continue
			}
			// Projection bounds the initial receipt. The entire original feed is
			// preserved by Capture and verified before computing the summary.
			p, err := capture(ctx, root, portals.Request{Portal: feed.Portal, DatasetID: feed.DatasetID, ResourceID: feed.ResourceID, Limit: 1, Columns: []string{"entity_index", "entity_id"}})
			var entry Entry
			if err == nil {
				entry, err = observe(ctx, root, IndexRequest{with.ID, p.CaptureID})
			}
			if err != nil {
				code := "capture_failed"
				var reason *snapshot.Error
				if errors.As(err, &reason) {
					code = reason.Code
				}
				batch.Failures = append(batch.Failures, Failure{with.Source.Key, feed.Kind, code})
				continue
			}
			batch.Entries = append(batch.Entries, entry)
		}
		if ctx.Err() != nil {
			return Batch{}, ctx.Err()
		}
		return batch, nil
	}
}

type HistoryRequest struct {
	Source     string `json:"source,omitempty"`
	ScheduleID string `json:"schedule_id,omitempty"`
	Kind       string `json:"kind,omitempty"`
	From       string `json:"from,omitempty" jsonschema:"Inclusive retrieval time, RFC3339 with offset."`
	Until      string `json:"until,omitempty" jsonschema:"Exclusive retrieval time, RFC3339 with offset."`
	Distinct   bool   `json:"distinct,omitempty" jsonschema:"Keep the earliest retrieval for each distinct payload within a schedule and feed."`
	TripID     string `json:"trip_id,omitempty" jsonschema:"Show the first matching row and count in each returned observation. Retain observations with zero hits."`
	StopID     string `json:"stop_id,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	Offset     int    `json:"offset,omitempty"`
}
type Historical struct {
	Entry
	Hits  *int      `json:"matching_rows,omitempty"`
	First *MatchRow `json:"first_match,omitempty"`
}
type HistoryResult struct {
	Observations int          `json:"observations"`
	Distinct     int          `json:"distinct_payloads"`
	First        string       `json:"first_fetched_at,omitempty"`
	Last         string       `json:"last_fetched_at,omitempty"`
	Entries      []Historical `json:"entries"`
	Page
	Note string `json:"note"`
}

func readEntries(ctx context.Context, root string, q HistoryRequest) ([]Entry, error) {
	if _, ok := source(q.Source); q.Source != "" && !ok {
		return nil, invalid("unknown GTFS schedule source")
	}
	if q.Kind != "" && q.Kind != "vehicle_positions" && q.Kind != "trip_updates" && q.Kind != "alerts" {
		return nil, invalid("unknown GTFS feed kind")
	}
	start, err1 := time.Parse(time.RFC3339, q.From)
	end, err2 := time.Parse(time.RFC3339, q.Until)
	if q.From != "" && err1 != nil || q.Until != "" && err2 != nil || q.From != "" && q.Until != "" && !start.Before(end) {
		return nil, invalid("expected increasing RFC3339 time bounds")
	}
	all, err := ids(root, observations, 100000)
	if err != nil {
		return nil, err
	}
	var hits []Entry
	for _, id := range all {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		b, err := verified(root, observations, id, ".json", 8192)
		if err != nil {
			return nil, err
		}
		var e Entry
		if json.Unmarshal(b, &e) != nil || e.ID != "" {
			return nil, mismatch()
		}
		at, err := time.Parse(time.RFC3339, e.FetchedAt)
		if err != nil {
			return nil, mismatch()
		}
		if q.Source != "" && q.Source != e.Source || q.Kind != "" && q.Kind != e.Kind || q.ScheduleID != "" && q.ScheduleID != e.ScheduleID || q.From != "" && at.Before(start) || q.Until != "" && !at.Before(end) {
			continue
		}
		e.ID = id
		hits = append(hits, e)
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].FetchedAt < hits[j].FetchedAt })
	return hits, nil
}

func History(ctx context.Context, root string, q HistoryRequest) (HistoryResult, error) {
	if err := pageArgs(q.Offset, &q.Limit); err != nil {
		return HistoryResult{}, err
	}
	hits, err := readEntries(ctx, root, q)
	if err != nil {
		return HistoryResult{}, err
	}
	out := HistoryResult{Entries: []Historical{}, Observations: len(hits), Note: "Counts cover archived retrievals in the time window. A repeated payload is not another update. Each returned receipt and schedule is verified. Trip and stop selection annotates each page entry, including zero hits. Missing polls and unobserved trains do not imply cancellations."}
	if len(hits) > 0 {
		out.First = hits[0].FetchedAt
		out.Last = hits[len(hits)-1].FetchedAt
	}
	seen := map[[3]string]bool{}
	type index struct {
		e Edition
		s *Schedule
	}
	loaded := map[string]index{}
	for _, v := range hits {
		key := [3]string{v.ScheduleID, v.Kind, v.Digest}
		if seen[key] && q.Distinct {
			continue
		}
		seen[key] = true
		if !out.include(q.Offset, q.Limit) {
			continue
		}
		// A page can span many editions. Retain at most one large index
		// per service while checking the returned observations.
		if previous, ok := loaded[v.Source]; !ok || previous.e.ID != v.ScheduleID {
			e, s, err := load(ctx, root, v.ScheduleID)
			if err != nil {
				return HistoryResult{}, err
			}
			if e.Source.Key != v.Source {
				return HistoryResult{}, mismatch()
			}
			loaded[v.Source] = index{e, s}
		}
		i := loaded[v.Source]
		p, err := portals.FullRT(ctx, root, v.CaptureID)
		if err != nil {
			return HistoryResult{}, err
		}
		a, err := analyze(ctx, i.e, i.s, p, MatchRequest{TripID: q.TripID, StopID: q.StopID, Limit: 1})
		if err != nil {
			return HistoryResult{}, err
		}
		expected := observation(a, p.Sources[len(p.Sources)-1].SHA256)
		expected.ID = v.ID
		if !reflect.DeepEqual(expected, v) {
			return HistoryResult{}, mismatch()
		}
		item := Historical{Entry: v}
		if q.TripID != "" || q.StopID != "" {
			item.Hits = &a.Total
			if a.Total > 0 {
				item.First = &a.Rows[0]
			}
		}
		out.Entries = append(out.Entries, item)
	}
	out.Distinct = len(seen)
	if b, err := json.Marshal(out); err != nil || len(b) > 512<<10 {
		return HistoryResult{}, problem("budget_exceeded", "reduce the GTFS history page size")
	}
	return out, nil
}
