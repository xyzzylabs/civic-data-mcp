package indicators

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
	"strings"
	"time"
)

// Edition separates the time the publisher says it changed a resource from
// the time we retrieved the catalog and any timestamps observed in the rows.
type Edition struct {
	Data     *sourcedir.Revision  `json:"data,omitempty"`
	Metadata *sourcedir.Revision  `json:"metadata,omitempty"`
	Other    []sourcedir.Revision `json:"other,omitempty"`
	Records  *int                 `json:"published_records,omitempty"`
	Resource string               `json:"resource_id,omitempty"`
	Reason   string               `json:"data_clock_status"`
}

func edition(row sourcedir.Row, resource string) *Edition {
	out := &Edition{Reason: "missing", Records: row.Records, Resource: resource}
	for _, v := range row.Revisions {
		switch v.Kind {
		case "metadata":
			out.Metadata = &v
		case "unknown":
			out.Other = append(out.Other, v)
		case "resource", "data":
			if v.Kind == "resource" {
				if resource == "" && row.Resources != 1 {
					out.Reason = "unselected_resource"
					continue
				}
				if resource != "" && resource != v.ResourceID {
					continue
				}
			}
			if out.Data != nil || out.Reason == "ambiguous" {
				out.Data = nil
				out.Reason = "ambiguous"
				continue
			}
			out.Data = &v
			if v.Kind == "resource" {
				out.Resource = v.ResourceID
			}
			out.Reason = publisherClock(v.Value).kind
		}
	}
	return out
}

type clockRange struct {
	low, high time.Time
	kind      string
}

// A naive publisher timestamp has no proven UTC offset. The full range
// avoids inferring order from an assumed local timezone or missing hours.
func publisherClock(raw string) clockRange {
	bad := clockRange{kind: "invalid"}
	if len(raw) < 10 || len(raw) > 35 || strings.HasPrefix(raw, "0000-") {
		return bad
	}
	const margin = 14 * time.Hour
	if day, err := time.Parse(time.DateOnly, raw); err == nil {
		return clockRange{day.Add(-margin), day.Add(24*time.Hour + margin - time.Nanosecond), "date_only"}
	}
	stamp := strings.Replace(raw, " ", "T", 1)
	if len(stamp) < 19 || strings.Contains(stamp, ",") {
		return bad
	}
	if t, err := time.Parse("2006-01-02T15:04:05", stamp); err == nil {
		return clockRange{t.Add(-margin), t.Add(margin), "zone_unspecified"}
	}
	if n := len(stamp); n >= 24 && (stamp[n-5] == '+' || stamp[n-5] == '-') {
		stamp = stamp[:n-2] + ":" + stamp[n-2:]
	}
	t, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || strings.HasSuffix(stamp, "-00:00") {
		return bad
	}
	_, offset := t.Zone()
	if offset > 14*3600 || offset < -14*3600 || !strings.HasSuffix(stamp, "Z") && stamp[len(stamp)-2:] > "59" {
		return bad
	}
	return clockRange{t, t, "zoned"}
}

type Freshness struct {
	DistributionKind string              `json:"distribution_kind" jsonschema:"Selected CKAN resource download route. upstream_api targets the linked dataset and may apply different filters. publisher_file points to the local download. unknown means neither route was verified. Clocks do not date the download contents."`
	DatastoreActive  *bool               `json:"datastore_active,omitempty" jsonschema:"Whether CKAN advertises a DataStore for this resource. Its rows may differ from the linked download."`
	Status           string              `json:"status"`
	Downstream       string              `json:"downstream,omitempty"`
	Copy             *sourcedir.Revision `json:"downstream_revision,omitempty"`
	Original         *sourcedir.Revision `json:"upstream_revision,omitempty"`
	Reason           string              `json:"reason,omitempty"`
	MinimumHours     *int64              `json:"minimum_lag_hours,omitempty"`
	MaximumHours     *int64              `json:"maximum_lag_hours,omitempty"`
	ValueEvidence    string              `json:"value_evidence,omitempty"`
}

func freshness(a, b docMarker, p *PairDocumentation) *Freshness {
	if p == nil || p.Link == "" || p.Link == "shared_reference" {
		return nil
	}
	f := &Freshness{Status: "unknown", DistributionKind: "unknown"}
	field := p.LeftField
	switch p.Link {
	case "left_references_right":
		f.Downstream = "left"
	case "right_references_left":
		f.Downstream = "right"
		a, b = b, a
		field = p.RightField
	default:
		f.Reason = "circular_reference"
		return f
	}
	if a.edition == nil || b.edition == nil || a.d == nil || b.d == nil || a.d.Status == "conflict" || b.d.Status == "conflict" {
		f.Reason = "missing_or_conflicting_metadata"
		return f
	}
	f.Copy, f.Original = a.edition.Data, b.edition.Data
	if f.Copy == nil || f.Original == nil {
		f.Reason = "no_unambiguous_data_clock"
		return f
	}
	// A reference attached to one resource says nothing about another
	// resource published in the same CKAN record.
	if strings.HasPrefix(field, "resources[") && strings.SplitN(field, ".", 2)[0] != strings.SplitN(f.Copy.Field, ".", 2)[0] {
		f.Reason = "reference_on_other_resource"
		return f
	}
	if a.d.Date == "" || a.d.Date != b.d.Date {
		f.Reason = "different_metadata_days"
		return f
	}
	f.DistributionKind, f.DatastoreActive = f.Copy.CKANDistribution(b.key.host, b.key.id)
	l, r := publisherClock(f.Copy.Value), publisherClock(f.Original.Value)
	day, err := time.Parse(time.DateOnly, a.d.Date)
	if err != nil || l.low.IsZero() || r.low.IsZero() {
		f.Reason = "invalid_clock"
		return f
	}
	if !l.low.Before(day.Add(38*time.Hour)) || !r.low.Before(day.Add(38*time.Hour)) {
		f.Reason = "future_timestamp"
		return f
	}
	switch {
	case l.high.Before(r.low):
		f.Status = "potentially_stale"
		// Whole-hour bounds, rounded outwards. Unix seconds avoid duration
		// saturation on distant dates and retain subsecond order.
		low := r.low.Unix() - l.high.Unix()
		if r.low.Nanosecond() < l.high.Nanosecond() {
			low--
		}
		high := r.high.Unix() - l.low.Unix()
		if r.high.Nanosecond() > l.low.Nanosecond() {
			high++
		}
		minHours, maxHours := low/3600, (high+3599)/3600
		f.MinimumHours, f.MaximumHours = &minHours, &maxHours
	case r.high.Before(l.low):
		f.Status = "downstream_newer"
	case l.kind == "zoned" && r.kind == "zoned":
		f.Status = "same_timestamp"
	default:
		f.Reason = "overlapping_clock_ranges"
	}
	return f
}

func freshnessChoices() []any {
	return []any{"potentially_stale", "downstream_newer", "same_timestamp", "unknown"}
}
