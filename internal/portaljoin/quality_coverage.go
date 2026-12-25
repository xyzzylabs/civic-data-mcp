package portaljoin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// QualityInput is used internally by the catalog assessor. It does not expose
// individual projected rows, native IDs or example cell values.
type QualityInput struct {
	Scope        Scope
	Dataset      portals.Dataset
	HistoryPages []portals.HistoryPage
	Duplicates   int
	Review       Review
	Calendar     *QualityCalendar
}

// BlockSubannual applies the history precision review to short publisher prefixes
// without changing the historical parser or the measured compatibility result.
// A history already enforces this rule when selecting its calendar fields.
func (in QualityInput) BlockSubannual(grain string) bool {
	s := in.Scope
	return s.History == nil && adapters.AnnualOnly(s.Portal, s.DatasetID) && grain != "" && grain != "year"
}

// QualityCalendar describes the union of eligible labels on one side at the
// requested join grain. A hole in this span is not proof of missing records.
type QualityCalendar struct {
	Grain     string `json:"grain"`
	Precision string `json:"source_precision"`
	Timezone  string `json:"timezone"`
	Basis     string `json:"basis"`
	First     string `json:"first_bucket,omitempty"`
	Last      string `json:"last_bucket,omitempty"`
	Observed  int    `json:"observed_buckets"`
	Span      *int   `json:"span_buckets,omitempty"`
	Absent    *int   `json:"absent_buckets,omitempty"`
}

// Calendar days cannot be counted by dividing elapsed seconds by 86400 in
// a daylight-saving zone. Hours, conversely, must distinguish both folds.
func calendarOrdinal(t time.Time, grain string) int64 {
	switch grain {
	case "hour":
		return t.Unix() / 3600
	case "day":
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400
	case "year":
		return int64(t.Year())
	default:
		month := int64(t.Year())*12 + int64(t.Month()) - 1
		if span, ok := intervals[grain]; ok {
			return month / int64(span.months)
		}
		return month
	}
}

func qualityCalendar(keys []keyed, precision string, q Request, w window) (*QualityCalendar, error) {
	c := &QualityCalendar{Grain: q.Grain, Precision: precision, Timezone: w.loc.String(), Basis: "observed_span"}
	seen := map[string]bool{}
	var lo, hi int64
	for _, k := range keys {
		if seen[k.bucket] {
			continue
		}
		t, err := parseBucket(k.bucket, q.Grain, w.loc)
		if err != nil {
			return nil, fail("verification_failed", "invalid eligible bucket label")
		}
		n := calendarOrdinal(t, q.Grain)
		if len(seen) == 0 || n < lo {
			lo = n
			c.First = k.bucket
		}
		if len(seen) == 0 || n > hi {
			hi = n
			c.Last = k.bucket
		}
		seen[k.bucket] = true
	}
	c.Observed = len(seen)
	if q.Start != "" {
		c.Basis = "requested_window"
		lo, hi = calendarOrdinal(w.start, q.Grain), calendarOrdinal(w.end, q.Grain)-1
	} else if c.Observed == 0 {
		c.Basis = "no_observed_span"
		return c, nil
	}
	span := int(hi - lo + 1)
	absent := span - c.Observed
	if absent < 0 {
		return nil, fail("verification_failed", "inconsistent eligible bucket count")
	}
	c.Span, c.Absent = &span, &absent
	return c, nil
}

func qualityDuplicates(ctx context.Context, rows []Row) (int, error) {
	seen := make(map[[32]byte]bool, len(rows))
	for i, r := range rows {
		if i%256 == 0 && ctx.Err() != nil {
			return 0, ctx.Err()
		}
		b, err := json.Marshal(r)
		if err != nil {
			return 0, err
		}
		seen[sha256.Sum256(b)] = true
	}
	return len(rows) - len(seen), nil
}

// InspectQuality verifies coverage with the same selectors, clock and exclusion
// rules as Join. Guarded compatibility outcomes get no invented eligible span.
// The caller supplies the result of the exact compatibility check.
func InspectQuality(ctx context.Context, root string, q Request, check CompatibilityResult) ([2]QualityInput, error) {
	var out [2]QualityInput
	w, err := q.validate()
	if err != nil {
		return out, err
	}
	if len(q.TerritoryTableIDs) != 0 {
		t, err := LoadTerritories(ctx, root, q.TerritoryTableIDs)
		if err != nil {
			return out, err
		}
		if err = w.useTerritories(q, t); err != nil {
			return out, err
		}
	}
	budget := byteLimit
	for i, in := range []Input{q.Left, q.Right} {
		var data table
		var p portals.Result
		var h *portals.History
		if in.SampleID != "" {
			p, h, err = portals.ReadSampleSet(ctx, root, in.SampleID)
			if err != nil {
				return out, err
			}
			for _, src := range p.Sources {
				budget -= src.Bytes
			}
			if budget < 0 {
				return out, fail("budget_exceeded", "expanded inputs exceed 64 MiB combined")
			}
			data = sampleTable(p, in.SampleID, h)
			if h != nil {
				out[i].HistoryPages = h.Manifest.Pages
			}
		} else if len(in.CaptureIDs) > 0 {
			data, err = loadSide(ctx, root, in, &budget)
			if err != nil {
				return out, err
			}
			// Scope carries query and receipt data. Retrieve the publisher's dataset
			// identity separately from the first verified page, even for full cubes.
			p, err = portals.Replay(ctx, root, portals.Lookup{ID: in.CaptureIDs[0]})
			if err != nil {
				return out, err
			}
		} else {
			return out, invalid("provide a capture sequence or expanded sample for each side")
		}
		if len(p.Datasets) != 1 {
			return out, fail("digest_mismatch", "expected one dataset per input")
		}
		out[i].Dataset = p.Datasets[0]
		out[i].Scope = data.scope
		out[i].Duplicates, err = qualityDuplicates(ctx, data.rows)
		if err != nil {
			return out, err
		}
		fields := in.TimeFields
		if check.TotalPairs != nil {
			s, keys, err := prepare(ctx, data, in, q, w)
			if err != nil {
				return out, err
			}
			expected := []*CompatibilitySide{check.Left, check.Right}[i]
			if expected == nil || expected.Rows != s.Scope.Rows || expected.EligibleRows != len(keys) || expected.Complete != s.Scope.Complete ||
				expected.Portal != s.Scope.Portal || expected.DatasetID != s.Scope.DatasetID {
				return out, fail("verification_failed", "quality scope differs from measured compatibility")
			}
			if s.Time != nil {
				fields = s.Time.Fields
				out[i].Calendar, err = qualityCalendar(keys, s.Time.Kind, q, w)
				if err != nil {
					return out, err
				}
			}
		} else if q.Grain != "" && len(fields) == 0 {
			a := temporalAxis(data, w.loc)
			if a.Selected != nil {
				fields = a.Selected.Fields
			} else if len(a.Candidates) == 1 {
				fields = a.Candidates[0].Fields
			}
		}
		out[i].Review = ReviewFields(data.scope.Portal, data.scope.DatasetID, slices.Clone(fields))
	}
	return out, ctx.Err()
}
