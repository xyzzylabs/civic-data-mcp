package resources

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/payloadcheck"
)

type AcquireQuery struct {
	PanelQuery
	DryRun bool `json:"dry_run" jsonschema:"True previews approved public requests. False can download and install a new immutable index."`
}
type Acquisition struct {
	Version    string    `json:"version"`
	PreviousID string    `json:"previous_index_id"`
	Preview    bool      `json:"dry_run"`
	Attempts   []Attempt `json:"attempts"`
	Installed  int       `json:"installed"`
	Result     Answer    `json:"result"`
}
type Attempt struct {
	DatasetID  string   `json:"dataset_id"`
	ID         string   `json:"resource_id"`
	RequestKey string   `json:"request_sha256"`
	State      string   `json:"state"`
	AccessDate string   `json:"access_date,omitempty"`
	SHA        string   `json:"sha256,omitempty"`
	Reasons    []string `json:"reasons,omitempty"`
}
type reader func(context.Context, string, int64) ([]byte, error)

func Online() module.Tool {
	return contracts.Contextual("acquire_resources", "Preview or fetch explicitly approved annual files for one series, check alternatives and repeat answer_panel. Only for requested public downloads. Start with dry_run true. No caller URLs.", func(ctx context.Context, root string, q AcquireQuery) (Acquisition, error) {
		return acquire(ctx, root, q, spaced(publichttp.ReadPortal, 2150*time.Millisecond))
	}, rules)
}

// A single request can select several editions on the same origin. Space
// their starts even when the previous edition failed or had no matching rows.
// An acquisition is sequential and has at most eight approved URLs.
func spaced(read reader, gap time.Duration) reader {
	next := map[string]time.Time{}
	return func(ctx context.Context, raw string, limit int64) ([]byte, error) {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, invalid("invalid acquisition address")
		}
		host := strings.ToLower(u.Hostname())
		if delay := time.Until(next[host]); delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		next[host] = time.Now().Add(gap)
		return read(ctx, raw, limit)
	}
}

var gate = make(chan struct{}, 1)

func acquire(ctx context.Context, root string, q AcquireQuery, fetch reader) (Acquisition, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return Acquisition{}, ctx.Err()
	}
	v, err := load(ctx, root, q.IndexID)
	if err != nil {
		return Acquisition{}, err
	}
	before, err := v.answer(ctx, q.PanelQuery)
	if err != nil {
		return Acquisition{}, err
	}
	out := Acquisition{Version: "resource-acquisition/v1", PreviousID: q.IndexID, Preview: q.DryRun, Result: before, Attempts: []Attempt{}}
	if before.Status == "covered" || before.Coverage.Unassessed > 0 {
		return out, nil
	}
	list, err := v.candidates(q.PanelQuery)
	if err != nil {
		return Acquisition{}, err
	}
	// Plan all eligible alternatives before touching the network. Refuse an
	// over-budget set instead of selecting the first few by arbitrary order.
	var planned []candidate
	seen := map[string]bool{}
	remaining, slots := maxBytes, 128
	for _, p := range v.publisher {
		for _, r := range p.data.Resources {
			if r.Capture != nil {
				remaining -= len(v.files[r.Capture.SHA])
				slots--
			}
		}
	}
	for _, c := range list {
		r := c.r
		if r.Approved == "" || r.Capture != nil {
			continue
		}
		if seen[r.Approved] {
			return Acquisition{}, invalid("ambiguous request across annual sources")
		}
		seen[r.Approved] = true
		planned = append(planned, c)
	}
	if len(planned) > min(8, slots) || len(planned)*maxTable > remaining {
		return Acquisition{}, fail("budget_exceeded", "review the approved file set and capture budget")
	}
	for _, c := range planned {
		if err := ctx.Err(); err != nil {
			return Acquisition{}, err
		}
		r := c.r
		out.Attempts = append(out.Attempts, Attempt{DatasetID: c.dataset, ID: r.ID, RequestKey: r.Approved, State: "planned"})
		a := &out.Attempts[len(out.Attempts)-1]
		if q.DryRun {
			continue
		}
		raw, err := fetch(ctx, r.URL, maxTable)
		a.AccessDate = time.Now().UTC().Format(time.DateOnly)
		if err != nil {
			a.State = "request_failed"
			if e, ok := err.(*snapshot.Error); ok {
				a.Reasons = []string{e.Code}
				if e.Code == "rate_limited" {
					return Acquisition{}, e
				}
			}
			continue
		}
		a.SHA = snapshot.Hash(raw)
		report := payloadcheck.Check(raw, r.Kind, true, r.Required)
		if !report.Valid {
			a.State = "rejected"
			a.Reasons = report.Reasons
			continue
		}
		panel, err := project(r, raw)
		if err != nil {
			a.State = "invalid_annual_table"
			continue
		}
		// A valid but unrelated edition cannot repair the request.
		matches := false
		for _, row := range panel.Rows {
			if row.Year < q.From || row.Year > q.To || !slices.Contains(q.Groups, row.Group) {
				continue
			}
			for j, m := range r.Annual.Measures {
				if row.Records[j] != 0 && slices.Contains(q.Measures, m.Name) {
					matches = true
				}
			}
		}
		if !matches {
			a.State = "no_matching_rows"
			continue
		}
		a.State = "checked"
		r.Capture = &Capture{SHA: a.SHA, AccessDate: a.AccessDate, Scope: "file"}
		v.files[a.SHA] = raw
		out.Installed++
	}
	if err := ctx.Err(); err != nil {
		return Acquisition{}, err
	}
	if out.Installed == 0 {
		return out, nil
	}
	if err := v.verify(ctx, ""); err != nil {
		return Acquisition{}, err
	}
	id, err := v.save(root)
	if err != nil {
		return Acquisition{}, err
	}
	q.IndexID = id
	out.Result, err = answer(ctx, root, q.PanelQuery)
	if err != nil {
		return Acquisition{}, err
	}
	return out, nil
}
