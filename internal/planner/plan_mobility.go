package planner

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
)

var isoDay = regexp.MustCompile(`\b20[0-9]{2}-[0-9]{2}-[0-9]{2}\b`)

func (p *PlanResult) day(q *PlanRequest) {
	days := isoDay.FindAllString(q.Question, -1)
	if len(days) > 1 || len(days) == 1 && q.Date != "" && q.Date != days[0] {
		p.block("conflicting_dates", "date", "Choose one flow date.")
		return
	}
	if len(days) == 1 {
		q.Date = days[0]
		q.Question = isoDay.ReplaceAllString(q.Question, " ")
	}
	if q.Date != "" {
		if _, err := time.Parse(time.DateOnly, q.Date); err != nil || q.Month != "" && q.Month != q.Date[:7] {
			p.block("invalid_date", "date", "Use a single YYYY-MM-DD departure date.")
			return
		}
		q.Month = q.Date[:7]
	}
}

func mobilityNamespace(id string) string {
	switch id {
	case catalog.FlowsID:
		return "flows"
	case catalog.RoadStateID, catalog.TravelTimeID:
		return "traffic"
	case catalog.GaugeSitesID, catalog.GaugeValuesID:
		return "gauges"
	}
	return ""
}

// Prefer a full release over a prefix only for the same date and municipality.
func (p *PlanResult) mobility(ctx context.Context, root string, q PlanRequest, ids []string, local []snapshot.Snapshot, pins map[string]string, nested []string) (bool, error) {
	if q.Date != "" && (len(ids) != 1 || ids[0] != catalog.FlowsID) {
		p.block("unsupported_date", "date", "Only district flows support a single departure date.")
		return true, nil
	}
	if len(ids) != 1 || mobilityNamespace(ids[0]) == "" {
		if len(nested) > 0 {
			p.block("unknown_snapshot", "snapshot_ids", "Choose an installed snapshot ID.", nested...)
			return true, nil
		}
		if slices.Contains(ids, catalog.FlowsID) {
			p.block("incompatible_sources", "datasets", "Read district flows separately. Their timezone is unknown.")
			return true, nil
		}
		return false, nil
	}
	id := ids[0]
	ns := mobilityNamespace(id)
	if len(nested) > 1 || len(nested) > 0 && len(pins) > 0 {
		p.block("incompatible_pins", "snapshot_ids", "Pin just the primary mobility snapshot.")
		return true, nil
	}
	if len(nested) == 0 && ns != "flows" && (len(pins) > 0 || slices.ContainsFunc(local, func(s snapshot.Snapshot) bool {
		return s.Source.DatasetID == id && (q.Month == "" || s.Source.DeclaredMonth == q.Month || ns == "gauges") && !strings.HasPrefix(s.Source.Parser, "native-ckan/")
	})) {
		return false, nil
	}
	inv, err := inventory.Installed(ctx, root, ns, q.Month, q.Clock)
	if err != nil {
		return false, err
	}
	if len(inv.Items) == 0 && len(nested) == 0 && ns != "flows" && len(inv.Problems) == 0 {
		return false, nil
	}
	if len(inv.Problems) > 0 && len(nested) == 0 {
		p.block("invalid_store", "snapshot_ids", "Run doctor to review invalid snapshots or specify an intact primary snapshot.")
		return true, nil
	}
	if q.District != "" || q.Place != "" || q.PairRadius != 0 || q.Context || q.Station != "" || ns != "gauges" && (q.Radius != 0 || q.Lat != 0 || q.Lon != 0) || ns != "traffic" && q.Clock != "" || len(pins) > 0 {
		p.block("incompatible_filters", "datasets", "Use the native mobility reader without unrelated area, weather, clock or join constraints.")
		return true, nil
	}
	if q.Grain != "" && (ns == "gauges" && q.Grain != "month" || ns != "gauges" && q.Grain != "hour") {
		p.block("unsupported_grain", "grain", "Choose the native time resolution.")
		return true, nil
	}
	var options []catalog.Installed
	full := map[string]bool{}
	for _, it := range inv.Items {
		s := it.Snapshot
		m := s.Source
		if m.DatasetID != id || it.Access.Tool == "" || q.City != "" && it.City != q.City || len(nested) > 0 && s.ID != nested[0] || m.Input.Synthetic && len(nested) == 0 {
			continue
		}
		if q.Year != "" && q.Year != it.Year || q.Date != "" && q.Date != it.Access.Date {
			continue
		}
		if q.Month != "" && (ns == "gauges" && !strings.HasPrefix(q.Month, it.Year+"-") || ns != "gauges" && m.DeclaredMonth != q.Month) {
			continue
		}
		if it.Access.Scope == "complete_daily_file" {
			full[m.DistributionID] = true
		}
		options = append(options, it)
	}
	options = slices.DeleteFunc(options, func(it catalog.Installed) bool {
		return it.Access.Scope == "partial_prefix" && full[it.Snapshot.Source.DistributionID]
	})
	if len(options) == 0 {
		field, code := "datasets", "missing_source"
		if len(nested) > 0 {
			field, code = "snapshot_ids", "unknown_snapshot"
		}
		p.block(code, field, "No matching mobility release. Check the date, territory and snapshot ID with search_datasets.")
		return true, nil
	}
	if len(options) > 1 {
		var choices []string
		for _, o := range options[:min(20, len(options))] {
			choices = append(choices, o.Snapshot.ID)
		}
		p.block("ambiguous_edition", "snapshot_ids", "Select an exact period or pin a primary release. Up to 20 IDs shown.", choices...)
		return true, nil
	}
	if len(nested) == 0 && q.Date == "" && ns == "flows" && (q.Month != "" || q.Year != "") {
		p.block("date_required", "date", "One daily file cannot answer for a month or year. Select the departure date.", options[0].Access.Date)
		return true, nil
	}
	if len(nested) == 0 && q.Year != "" && ns == "traffic" {
		p.block("month_required", "month", "Select a traffic month within the year.", options[0].Snapshot.Source.DeclaredMonth)
		return true, nil
	}
	it := options[0]
	a := it.Access
	p.Sources = []PlanSource{{DatasetID: id, SnapshotID: it.Snapshot.ID, Kind: a.Scope, City: it.City, Edition: it.Year, Reason: "Installed mobility release", Synthetic: it.Snapshot.Source.Input.Synthetic}}
	for _, need := range a.Requires {
		switch need {
		case "month":
			p.block("month_required", "month", "Choose a YYYY-MM profile month.")
		case "road_clock":
			p.block("clock_required", "road_clock", "Pass Europe/Madrid only if accepting the local clock assumption.")
		default:
			p.block("dependency_unavailable", "snapshot_ids", need)
		}
	}
	if len(p.Issues) > 0 {
		return true, nil
	}
	switch ns {
	case "gauges":
		if q.Radius != 0 || q.Lat != 0 || q.Lon != 0 {
			if q.Radius < 1 || q.Radius > 10000 || q.Lat < 41.3 || q.Lat > 41.48 || q.Lon < 2.05 || q.Lon > 2.25 {
				p.block("invalid_circle", "radius_m", "Use a Barcelona point and radius between 1 and 10000 metres.")
				return true, nil
			}
			a.Arguments["lat"] = q.Lat
			a.Arguments["lon"] = q.Lon
			a.Arguments["radius_m"] = q.Radius
		}
		p.note("Monthly day-type profiles are infrastructure context, without hourly counts.")
	case "flows":
		if a.Scope == "partial_prefix" && len(nested) == 0 {
			p.block("partial_release", "snapshot_ids", "Only a prefix is installed. Pin it explicitly to inspect the sample.", it.Snapshot.ID)
			return true, nil
		}
		p.note("Departure date " + a.Date + " for municipality " + a.Municipality + ". Timezone and DST are unconfirmed. Unreported cells are unknown.")
		if a.Scope == "partial_prefix" {
			p.note("Prefix sample only. No district totals.")
		}
	case "traffic":
		p.note("Europe/Madrid is assumed. Ambiguous local times are excluded. Selected month " + it.Snapshot.Source.DeclaredMonth + ".")
	}
	p.Status, p.Tool, p.MobilityArguments = "ready", a.Tool, a.Arguments
	return true, nil
}
