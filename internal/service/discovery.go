package service

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/flows"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

type inventory struct {
	items    []catalog.Installed
	problems []Problem
}
type Problem struct {
	Namespace  string `json:"namespace"`
	SnapshotID string `json:"snapshot_id,omitempty"`
	Code       string `json:"code"`
}

func codeOf(err error) string {
	var e *snapshot.Error
	if errors.As(err, &e) {
		return e.Code
	}
	if errors.Is(err, os.ErrNotExist) {
		return "missing_file"
	}
	return "unavailable"
}

func (inv *inventory) scan(ctx context.Context, root, ns, month, clock string) error {
	dir := root
	if ns != "root" {
		dir = filepath.Join(root, ns)
	}
	st, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !st.IsDir() {
		return fail("invalid_store", "expected a local directory")
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	entries, err := f.ReadDir(4097)
	f.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if len(entries) > 4096 {
		return fail("budget_exceeded", "too many store entries")
	}
	var ids []string
	for _, e := range entries {
		if snapshot.DigestPattern.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	slices.Sort(ids)
	var found []snapshot.Snapshot
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		var s snapshot.Snapshot
		if ns == "flows" {
			s, err = flows.Inspect(root, id)
		} else {
			s, err = snapshot.Inspect(dir, id)
		}
		if err != nil {
			inv.problems = append(inv.problems, Problem{ns, id, codeOf(err)})
			continue
		}
		found = append(found, s)
	}
	// Dependency lookup is keyed by exact file and synthetic/public status.
	byFile := map[string][]string{}
	byCapture := map[[2]string][]string{}
	key := func(name string, synth bool) string {
		if synth {
			return "synthetic/" + name
		}
		return "public/" + name
	}
	for _, s := range found {
		k := key(s.Source.Input.File, s.Source.Input.Synthetic)
		byFile[k] = append(byFile[k], s.ID)
		capture := [2]string{k, s.Source.AccessDate}
		byCapture[capture] = append(byCapture[capture], s.ID)
	}
	for _, s := range found {
		m := s.Source
		args := map[string]any{"snapshot_id": s.ID}
		x := catalog.Installed{Snapshot: s, City: "barcelona", Access: catalog.Access{Namespace: ns, Tool: "describe_dataset", Arguments: args, Scope: "native"}}
		a := &x.Access
		dep := func(field, name string) {
			k := key(name, m.Input.Synthetic)
			ids := byFile[k]
			// A combined archive may contain several copies. Only prefer a
			// single match captured with this release. The reader still checks
			// dataset ID, distribution ID, file name, schema, and raw bytes.
			if len(ids) > 1 && m.AccessDate != "" {
				if same := byCapture[[2]string{k, m.AccessDate}]; len(same) == 1 {
					ids = same
				}
			}
			switch len(ids) {
			case 0:
				a.Requires = append(a.Requires, "missing:"+name)
			case 1:
				args[field] = ids[0]
			default:
				a.Requires = append(a.Requires, "ambiguous:"+name)
			}
		}
		if len(m.DeclaredMonth) == 7 {
			x.Year = m.DeclaredMonth[:4]
		}
		switch ns {
		case "root":
			if m.Profile != nil {
				x.City = m.Profile.City
				x.Year = m.Profile.Edition
				a.Scope = "pack"
			}
		case "flows":
			a.Municipality, a.Date, _ = strings.Cut(m.DistributionID, "/")
			if a.Municipality != "08019" {
				x.City = a.Municipality
			}
			a.Scope = "complete_daily_file"
			if strings.HasSuffix(m.Input.File, ".prefix") {
				a.Scope = "partial_prefix"
			}
			a.Clock = "departure_zone_unconfirmed"
			a.Tool = "read_mobility_flows"
			args["limit"] = 10
		case "traffic":
			switch m.Parser {
			case "native-traffic/v1":
				dep("metadata_snapshot_id", "traffic554.json")
				dep("geometry_snapshot_id", "transit_relacio_trams.csv")
				a.Scope = "road_states"
			case "native-travel/v1":
				dep("metadata_snapshot_id", "traffic553.json")
				a.Scope = "itinerary_diagnostic"
			case "native-road-map/v1", "native-ckan/v1":
				a.Scope = "reference"
				a.Tool = ""
				a.Arguments = nil
			default:
				a.Scope = "unrecognized"
				a.Tool = ""
				a.Arguments = nil
				a.Requires = []string{"unsupported_edition"}
			}
			if a.Tool != "" {
				a.Tool = "read_traffic"
				a.Clock = "unzoned_local_labels"
				args["limit"] = 10
				if clock == "Europe/Madrid" {
					args["road_clock"] = clock
				} else {
					a.Requires = append(a.Requires, "road_clock")
				}
			}
		case "gauges":
			a.Tool = "read_mobility_gauges"
			a.Scope = "monthly_day_type_profile"
			x.Year, _, _ = strings.Cut(m.Input.File, "_")
			delete(args, "snapshot_id")
			switch m.Parser {
			case "native-gauge-sites/v1":
				args["inventory_snapshot_id"] = s.ID
				dep("profile_snapshot_id", x.Year+"_aforament_detall_valor.csv")
			case "native-gauge-values/v1":
				args["profile_snapshot_id"] = s.ID
				dep("inventory_snapshot_id", x.Year+"_aforament_descripcio.csv")
			default:
				a.Requires = append(a.Requires, "unsupported_edition")
			}
			if month != "" && strings.HasPrefix(month, x.Year+"-") {
				args["month"] = month
			} else {
				a.Requires = append(a.Requires, "month")
			}
		}
		inv.items = append(inv.items, x)
	}
	return nil
}

func installed(ctx context.Context, root, only, month, clock string) (inventory, error) {
	var inv inventory
	if clock != "" && clock != "Europe/Madrid" {
		return inv, fail("invalid_request", "only an explicit Europe/Madrid assumption is supported")
	}
	if _, err := time.Parse("2006-01", month); month != "" && err != nil {
		return inv, fail("invalid_request", "expected YYYY-MM")
	}
	for _, ns := range []string{"root", "flows", "traffic", "gauges"} {
		if only == "mobility" && ns == "root" || only != "" && only != "mobility" && only != ns {
			continue
		}
		if err := inv.scan(ctx, root, ns, month, clock); err != nil {
			if ctx.Err() != nil {
				return inv, ctx.Err()
			}
			inv.problems = append(inv.problems, Problem{Namespace: ns, Code: codeOf(err)})
		}
	}
	return inv, nil
}

func SearchDatasets(ctx context.Context, root string, q catalog.Request) (catalog.Result, error) {
	inv, err := installed(ctx, root, "mobility", q.Month, q.RoadClock)
	if err != nil {
		return catalog.Result{}, err
	}
	r, err := catalog.SearchWith(root, q, inv.items)
	if len(inv.problems) > 0 {
		r.Scope += " Some mobility snapshots failed inspection. Run doctor for details."
	}
	return r, err
}

func (cfg *configuration) search(ctx context.Context, root string, q catalog.Request) (catalog.Result, error) {
	r, err := SearchDatasets(ctx, root, q)
	for _, m := range r.Matches {
		for _, e := range m.Editions {
			if a := e.Access; a != nil && a.Tool != "" && !slices.Contains(cfg.Tools, a.Tool) {
				a.Requires = append(a.Requires, "profile:transport")
			}
		}
	}
	return r, err
}

func (cfg *configuration) plan(ctx context.Context, root string, q PlanRequest) (PlanResult, error) {
	p, err := planContext(ctx, root, q)
	if err == nil && p.Status == "ready" && !slices.Contains(cfg.Tools, p.Tool) {
		blocked := PlanResult{Status: "blocked", Version: p.Version, Sources: p.Sources}
		blocked.block("profile_required", "datasets", "Enable the all profile to call "+p.Tool+".")
		return blocked, nil
	}
	return p, err
}
