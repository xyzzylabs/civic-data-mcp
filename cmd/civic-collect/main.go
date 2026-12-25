// Command civic-collect performs one bounded collection. An optional server
// scheduler owns the cadence. It never removes observations or changes earlier stores.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"
	_ "time/tzdata"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/rail"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type report struct {
	Started       string            `json:"started_at"`
	Finished      string            `json:"finished_at"`
	Partition     string            `json:"partition"`
	State         string            `json:"state"`
	Schedules     map[string]string `json:"schedules"`
	RefreshErrors map[string]string `json:"refresh_errors"`
	Batch         rail.Batch        `json:"batch"`
}
type preparer func(context.Context, string, rail.PrepareRequest) (rail.Edition, error)
type sweep func(context.Context, string, rail.Collection) (rail.Batch, error)

func code(err error) string {
	var p *snapshot.Error
	if errors.As(err, &p) {
		return p.Code
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "collection_error"
}
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }
func partition(t time.Time) string {
	y, w := t.ISOWeek()
	return fmt.Sprintf("%04d-W%02d", y, w)
}

// The root is private. Never follow an existing symlink to write a partition
// or a report into a different tree.
func privateDir(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return errors.New("expected a private collection subdirectory")
	}
	return nil
}

func poll(ctx context.Context, base string, now time.Time, free uint64, prepare preparer, collect sweep) report {
	r := report{Started: stamp(now), Partition: partition(now), State: "ok", Schedules: map[string]string{}, RefreshErrors: map[string]string{}}
	if free < 10<<30 {
		r.State = "low_disk"
		return r
	}
	dir := filepath.Join(base, r.Partition)
	if err := privateDir(dir); err != nil {
		r.State = "store_error"
		return r
	}
	list, err := rail.List(dir, struct{}{})
	if err != nil {
		r.State = code(err)
		return r
	}
	today := now.Format("20060102")
	var q rail.Collection
	for _, src := range list.Sources {
		var current rail.Edition
		for _, e := range list.Editions {
			if e.Source.Key == src.Key && e.First <= today && e.Last >= today {
				current = e
				break
			}
		}
		prev, _ := time.Parse(time.RFC3339, current.FetchedAt)
		// Refresh once per local day. Keep a still-valid edition during an outage.
		if current.ID == "" || prev.In(now.Location()).Format("20060102") != today {
			// Avoid retrying a broken schedule download on every tick.
			backoff := filepath.Join(dir, "retry-"+src.Key)
			if st, err := os.Lstat(backoff); err == nil && now.Sub(st.ModTime()) < 30*time.Minute {
				r.RefreshErrors[src.Key] = "refresh_backoff"
			} else {
				fetchCtx, cancel := context.WithTimeout(ctx, 22*time.Second)
				next, err := prepare(fetchCtx, dir, rail.PrepareRequest{Source: src.Key})
				cancel()
				if err != nil || next.First > today || next.Last < today {
					if err != nil {
						r.RefreshErrors[src.Key] = code(err)
					} else {
						r.RefreshErrors[src.Key] = "outside_calendar"
					}
					if atomic(backoff, []byte(r.Started)) != nil {
						r.State = "store_error"
						return r
					}
				} else {
					current = next
				}
			}
		}
		if current.ID != "" {
			q.ScheduleIDs = append(q.ScheduleIDs, current.ID)
			r.Schedules[src.Key] = current.ID
		}
	}
	if len(q.ScheduleIDs) == 0 {
		r.State = "no_schedules"
		return r
	}
	r.Batch, err = collect(ctx, dir, q)
	if err != nil {
		r.State = code(err)
	} else if len(r.RefreshErrors) > 0 || len(r.Batch.Failures) > 0 || len(r.Batch.Entries) == 0 {
		r.State = "partial"
	}
	return r
}

func atomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func run(base string) error {
	if !filepath.IsAbs(base) {
		return errors.New("expected an absolute collection directory")
	}
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	st, err := os.Lstat(base)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return errors.New("expected a private collection directory")
	}
	release, free, err := guard(base)
	if err != nil {
		return err
	}
	defer release()
	zone, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 105*time.Second)
	defer cancel()
	now := time.Now().In(zone)
	engine := new(portals.Engine)
	r := poll(ctx, base, now, free, rail.Prepare, rail.Collector(engine.Capture))
	r.Finished = stamp(time.Now())
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := atomic(filepath.Join(base, "status.json"), data); err != nil {
		return err
	}
	if r.State != "low_disk" {
		// Write one private report per sweep, including explicit partial failures.
		parent := filepath.Join(base, "polls")
		if err := privateDir(parent); err != nil {
			return err
		}
		dir := filepath.Join(parent, r.Partition)
		if err := privateDir(dir); err != nil {
			return err
		}
		if err := atomic(filepath.Join(dir, now.UTC().Format("20060102T150405.000000000Z")+".json"), data); err != nil {
			return err
		}
	}
	if r.State != "ok" {
		return errors.New(r.State)
	}
	return nil
}
func main() {
	root := flag.String("root", "", "private collection directory")
	online := flag.Bool("online", false, "allow official schedule and feed acquisition")
	flag.Parse()
	if !*online || *root == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: civic-collect -online -root ABSOLUTE_DIR")
		os.Exit(2)
	}
	if err := run(*root); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
