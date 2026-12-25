// Package diagnostics verifies a bounded page of the configured local store.
package diagnostics

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/gauges"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/traffic"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/flows"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/native"
)

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

type DoctorRequest struct {
	Namespace string `json:"namespace,omitempty" jsonschema:"root, flows, traffic or gauges. Defaults to all four snapshot namespaces."`
	Month     string `json:"month,omitempty" jsonschema:"YYYY-MM. Filter monthly editions and select the gauge profile month. Reference files remain visible."`
	RoadClock string `json:"road_clock,omitempty" jsonschema:"Explicit Europe/Madrid assumption for unzoned traffic timestamps."`
	Verify    bool   `json:"verify,omitempty" jsonschema:"Recheck original digests and run supported readers on this page. May read large local files."`
	Offset    int    `json:"offset,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}
type Check struct {
	ID        string         `json:"snapshot_id,omitempty"`
	Dataset   string         `json:"dataset_id,omitempty"`
	City      string         `json:"city,omitempty"`
	Month     string         `json:"month,omitempty"`
	Year      string         `json:"edition_year,omitempty"`
	Synthetic bool           `json:"synthetic,omitempty"`
	Access    catalog.Access `json:"access"`
	Status    string         `json:"status"`
	Error     string         `json:"error,omitempty"`
	Counts    map[string]int `json:"counts,omitempty"`
}
type Report struct {
	Configuration inventory.Configuration `json:"configuration"`
	Status        string                  `json:"status" jsonschema:"empty, inspected, verified or attention. Verification applies to the returned page only."`
	Total         int                     `json:"total"`
	Next          int                     `json:"next_offset,omitempty"`
	Checks        []Check                 `json:"checks"`
}

func Inspect(ctx context.Context, cfg *inventory.Configuration, root string, q DoctorRequest) (Report, error) {
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.Offset < 0 || q.Limit < 1 || q.Limit > 20 || !slices.Contains([]string{"", "root", "flows", "traffic", "gauges"}, q.Namespace) {
		return Report{}, fail("invalid_request", "invalid namespace or page")
	}
	inv, err := inventory.Installed(ctx, root, q.Namespace, q.Month, q.RoadClock)
	if err != nil {
		return Report{}, err
	}
	r := Report{Configuration: *cfg, Checks: []Check{}, Status: "inspected"}
	for _, p := range inv.Problems {
		r.Checks = append(r.Checks, Check{ID: p.SnapshotID, Access: catalog.Access{Namespace: p.Namespace}, Status: "invalid", Error: p.Code})
	}
	for _, item := range inv.Items {
		m := item.Snapshot.Source
		if q.Month != "" && (m.DeclaredMonth != "" && m.DeclaredMonth != q.Month || item.Year != "" && !strings.HasPrefix(q.Month, item.Year+"-")) {
			continue
		}
		a := item.Access
		if q.Month != "" && a.Scope == "reference" {
			continue
		}
		c := Check{ID: item.Snapshot.ID, Dataset: m.DatasetID, City: item.City, Month: m.DeclaredMonth, Year: item.Year, Synthetic: m.Input.Synthetic, Access: a, Status: "present"}
		if cfg.Profile != inventory.UniversalProfile {
			cfg.RestrictAccess(&c.Access, "all")
		}
		if len(c.Access.Requires) > 0 {
			c.Status = "blocked"
		}
		r.Checks = append(r.Checks, c)
	}
	r.Total = len(r.Checks)
	if q.Offset > 0 && q.Offset >= r.Total {
		return Report{}, fail("invalid_request", "offset outside snapshot inventory")
	}
	end := min(r.Total, q.Offset+q.Limit)
	r.Checks = r.Checks[q.Offset:end]
	if end < r.Total {
		r.Next = end
	}
	if q.Verify {
		r.Status = "verified"
	}
	if r.Total == 0 {
		r.Status = "empty"
	}
	for i := range r.Checks {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		c := &r.Checks[i]
		if q.Verify && c.Status != "invalid" {
			if err := c.verify(ctx, root); err != nil {
				c.Status = "invalid"
				c.Error = inventory.CodeOf(err)
			} else if c.Status == "present" {
				c.Status = "verified"
			}
		}
		// Verification uses this provider's local readers. Restrict the
		// returned follow-up operation only after checking the original bytes.
		if cfg.Profile == inventory.UniversalProfile {
			cfg.RestrictAccess(&c.Access, "all")
			if len(c.Access.Requires) > 0 && c.Status != "invalid" {
				c.Status = "blocked"
			}
		}
		if c.Error != "" || c.Status == "blocked" || c.Access.Scope == "partial_prefix" {
			r.Status = "attention"
		}
	}
	return r, ctx.Err()
}

func (c *Check) verify(ctx context.Context, root string) error {
	a := c.Access
	b, err := json.Marshal(a.Arguments)
	if err != nil {
		return err
	}
	if a.Namespace != "flows" && (a.Tool == "" || len(a.Requires) > 0) {
		dir := root
		if a.Namespace != "root" {
			dir = filepath.Join(dir, a.Namespace)
		}
		_, _, err = snapshot.LoadIndex(dir, c.ID)
		return err
	}
	switch a.Tool {
	case "describe_dataset":
		_, err = native.DescribeDataset(root, native.DatasetRequest{SnapshotID: c.ID})
	case "read_traffic":
		var q traffic.Request
		if err = json.Unmarshal(b, &q); err != nil {
			return err
		}
		v, e := traffic.Read(ctx, root, q)
		if e != nil {
			return e
		}
		c.Counts = map[string]int{"expected_hours": v.ExpectedHours, "current_hours": v.CurrentHours, "missing_hours": v.MissingHours, "excluded_clock_rows": v.ExcludedClockRows}
		for _, gap := range v.Gaps {
			start, err := time.Parse(time.RFC3339, gap.Start)
			if err != nil {
				return err
			}
			end, err := time.Parse(time.RFC3339, gap.End)
			if err != nil {
				return err
			}
			c.Counts[strings.TrimSuffix(gap.Reason, "_hour")+"_hours"] += int(end.Sub(start) / time.Hour)
		}
		if v.Summary.States != nil {
			c.Counts["no_data_rows"] = v.Summary.States.NoData
			c.Counts["closure_rows"] = v.Summary.States.Closed
		} else if v.Summary.Travel != nil {
			c.Counts["unavailable_rows"] = v.Summary.Travel.Unavailable
			c.Counts["available_nonpositive_rows"] = v.Summary.Travel.AvailableNonpositive
		}
		if v.Geometry != nil {
			c.Counts["unlocated_ids"] = len(v.Geometry.MissingIDs)
		}
	case "read_mobility_gauges":
		var q gauges.Request
		if err = json.Unmarshal(b, &q); err != nil {
			return err
		}
		v, e := gauges.Read(ctx, root, q)
		if e != nil {
			return e
		}
		c.Counts = map[string]int{"numeric_zero": v.Summary.Zero, "absent": v.Summary.Absent, "unavailable": v.Summary.Unavailable, "blank": v.Summary.Blank, "numeric": v.Summary.Numeric}
	case "read_mobility_flows":
		v, e := flows.Read(ctx, root, flows.Request{SnapshotID: c.ID, Limit: 1})
		if e != nil {
			return e
		}
		c.Counts = map[string]int{"with_rows": v.Selection.WithRows, "excluded_zone": v.Selection.Excluded, "demographic_labels_withheld_rows": v.Audit.Withheld}
		if v.Partial {
			c.Counts["absent_in_prefix"] = v.Selection.Absent
		} else {
			c.Counts["unreported"] = v.Selection.Absent
		}
	}
	return err
}
