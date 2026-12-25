package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/rail"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Tests inject a fixed clock, synthetic metadata and in-process callbacks.
// They never start the collector or reach a publisher.
func localAt(t *testing.T, utc string) time.Time {
	t.Helper()
	now, err := time.Parse(time.RFC3339, utc)
	if err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	return now.In(zone)
}

func TestCollectorPartitionAndUTCStamp(t *testing.T) {
	for _, tc := range []struct{ utc, week string }{
		{"2024-12-29T22:59:59Z", "2024-W52"},
		{"2024-12-29T23:00:00Z", "2025-W01"},
		{"2025-03-30T21:59:59Z", "2025-W13"},
		{"2025-03-30T22:00:00Z", "2025-W14"},
		{"2025-10-26T00:30:00Z", "2025-W43"},
		{"2025-10-26T01:30:00Z", "2025-W43"},
	} {
		now := localAt(t, tc.utc)
		if partition(now) != tc.week || stamp(now) != tc.utc {
			t.Fatalf("at %s: partition=%s stamp=%s", now, partition(now), stamp(now))
		}
	}
}

func TestCollectorGuards(t *testing.T) {
	now := localAt(t, "2025-04-04T20:00:00Z")
	root := t.TempDir()
	if r := poll(t.Context(), root, now, (10<<30)-1, nil, nil); r.State != "low_disk" {
		t.Fatal(r)
	}
	if items, err := os.ReadDir(root); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return
	}
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(root, partition(now))); err != nil {
		t.Fatal(err)
	}
	if r := poll(t.Context(), root, now, 10<<30, nil, nil); r.State != "store_error" {
		t.Fatal(r)
	}
	if items, err := os.ReadDir(target); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	release, _, err := guard(root)
	if err != nil {
		t.Fatal(err)
	}
	if second, _, err := guard(root); err == nil {
		second()
		release()
		t.Fatal("overlapping collection permitted")
	}
	release()
	again, _, err := guard(root)
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestCollectorPartialSweep(t *testing.T) {
	now := localAt(t, "2025-04-23T12:00:00Z")
	for _, tc := range []struct {
		name              string
		entries, failures int
		err               error
		state             string
	}{
		{"success", 1, 0, nil, "ok"},
		{"feed error", 1, 1, nil, "partial"},
		{"all feeds failed", 0, 1, nil, "partial"},
		{"empty", 0, 0, nil, "partial"},
		{"timeout", 0, 0, context.DeadlineExceeded, "timeout"},
		{"unexpected error", 0, 0, errors.New("private details"), "collection_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			var ids []string
			called := 0
			prepare := func(ctx context.Context, dir string, q rail.PrepareRequest) (rail.Edition, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("missing acquisition deadline")
				}
				if dir != filepath.Join(root, partition(now)) {
					t.Fatal(dir)
				}
				ids = append(ids, q.Source)
				return rail.Edition{ID: q.Source, First: "20250423", Last: "20250423"}, nil
			}
			collect := func(_ context.Context, dir string, q rail.Collection) (rail.Batch, error) {
				called++
				if dir != filepath.Join(root, partition(now)) || len(ids) != 3 || !slices.Equal(ids, q.ScheduleIDs) {
					t.Fatal(dir, q)
				}
				return rail.Batch{Entries: make([]rail.Entry, tc.entries), Failures: make([]rail.Failure, tc.failures)}, tc.err
			}
			r := poll(t.Context(), root, now, 10<<30, prepare, collect)
			if called != 1 || r.State != tc.state || len(r.Schedules) != len(ids) || len(r.Batch.Entries) != tc.entries || len(r.Batch.Failures) != tc.failures {
				t.Fatal(called, r)
			}
		})
	}
}

// Only schedule metadata is needed for selection. The fake sweep accepts the
// selected IDs without opening a ZIP or writing an observation.
func saveTestEdition(t *testing.T, dir string, src rail.Source, at string) string {
	t.Helper()
	ed := rail.Edition{Source: src, SHA256: strings.Repeat("a", 64), FetchedAt: at, First: "20250401", Last: "20250430"}
	b, err := json.Marshal(ed)
	if err != nil {
		t.Fatal(err)
	}
	id := snapshot.Hash(b)
	folder := filepath.Join(dir, "gtfs-schedules")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, id+".json"), b, 0400); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCollectorRefreshAndBackoff(t *testing.T) {
	root := t.TempDir()
	now := localAt(t, "2025-04-22T22:30:00Z") // Already April 23 in Madrid.
	dir := filepath.Join(root, partition(now))
	list, err := rail.List(dir, struct{}{})
	if err != nil || len(list.Sources) != 3 {
		t.Fatal(list, err)
	}
	a, b, c := list.Sources[0], list.Sources[1], list.Sources[2]
	sameDay := saveTestEdition(t, dir, a, "2025-04-22T22:05:00Z")
	previousDay := saveTestEdition(t, dir, b, "2025-04-22T21:50:00Z")
	attempts := map[string]int{}
	prepare := func(_ context.Context, _ string, q rail.PrepareRequest) (rail.Edition, error) {
		attempts[q.Source]++
		if q.Source == a.Key {
			t.Fatal("already fetched on this Madrid calendar day")
		}
		if attempts[q.Source] > 1 {
			return rail.Edition{ID: "fresh-" + q.Source, First: "20250423", Last: "20250423"}, nil
		}
		if q.Source == b.Key {
			return rail.Edition{}, &snapshot.Error{Code: "fetch_failed", Message: "publisher unavailable"}
		}
		return rail.Edition{First: "20250401", Last: "20250422"}, nil
	}
	var got []string
	sweep := func(_ context.Context, _ string, q rail.Collection) (rail.Batch, error) {
		got = q.ScheduleIDs
		return rail.Batch{Entries: []rail.Entry{{Source: a.Key}}}, nil
	}
	r := poll(t.Context(), root, now, 10<<30, prepare, sweep)
	if r.State != "partial" || r.RefreshErrors[b.Key] != "fetch_failed" || r.RefreshErrors[c.Key] != "outside_calendar" || !slices.Equal(got, []string{sameDay, previousDay}) {
		t.Fatal(r, got)
	}
	for _, src := range []rail.Source{b, c} {
		marker := filepath.Join(dir, "retry-"+src.Key)
		if err := os.Chtimes(marker, now, now); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(marker)
		if err != nil || st.Mode().Perm()&0077 != 0 {
			t.Fatal(st, err)
		}
	}
	r = poll(t.Context(), root, now.Add(30*time.Minute-time.Second), 10<<30, prepare, sweep)
	if r.State != "partial" || r.RefreshErrors[b.Key] != "refresh_backoff" || r.RefreshErrors[c.Key] != "refresh_backoff" || attempts[b.Key] != 1 || attempts[c.Key] != 1 || !slices.Equal(got, []string{sameDay, previousDay}) {
		t.Fatal(r, attempts, got)
	}
	r = poll(t.Context(), root, now.Add(30*time.Minute), 10<<30, prepare, sweep)
	if r.State != "ok" || len(r.RefreshErrors) != 0 || !slices.Equal(got, []string{sameDay, "fresh-" + b.Key, "fresh-" + c.Key}) {
		t.Fatal(r, attempts, got)
	}
}

func TestCollectorNoSchedules(t *testing.T) {
	now := localAt(t, "2025-04-23T12:00:00Z")
	unavailable := func(context.Context, string, rail.PrepareRequest) (rail.Edition, error) {
		return rail.Edition{}, context.DeadlineExceeded
	}
	r := poll(t.Context(), t.TempDir(), now, 10<<30, unavailable, nil)
	if r.State != "no_schedules" || len(r.Schedules) != 0 || len(r.RefreshErrors) != 3 {
		t.Fatal(r)
	}
	for _, reason := range r.RefreshErrors {
		if reason != "timeout" {
			t.Fatal(reason)
		}
	}
}
