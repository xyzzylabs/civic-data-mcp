package portals

import (
	"context"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Expand is an operator-only read of one projected data page from a LoadSeeds
// entry. It uses the frozen catalogue and the same query adapters as Probe.
// Keep the raw body private. It may contain unprojected columns (CKAN, CIDO)
// or one extra row used to detect a following page (Socrata).
func (e *Engine) Expand(ctx context.Context, s Seed, q Request) (Result, []byte, error) {
	out, raw, err := expanded(ctx, s, q, e.download)
	return out, slices.Clone(raw), err
}

// ReplayExpanded verifies the data receipt against the adapter-generated URL
// and body, then parses the page offline using the original catalogue seed.
func ReplayExpanded(ctx context.Context, s Seed, q Request, src Source, raw []byte) (Result, error) {
	out, _, err := expanded(ctx, s, q, func(context.Context, string) (payload, error) {
		return payload{src, raw}, nil
	})
	return out, err
}

func expandedEndpoint(s Seed, raw string) bool {
	switch s.Route {
	case "socrata":
		return s.Portal == "generalitat" && strings.HasPrefix(raw, sodaBase+"/resource/"+s.DatasetID+".json?")
	case "ckan_datastore":
		site, ok := ckanSites[s.Portal]
		return ok && strings.HasPrefix(raw, site+"/api/3/action/datastore_search?")
	case "diba_cido":
		base, _, _ := strings.Cut(raw, "?")
		return s.Portal == "diba" && dibaCIDOURL.MatchString(base)
	}
	return false
}

func expanded(ctx context.Context, s Seed, q Request, read reader) (Result, []byte, error) {
	// Only the operator's row limit differs from ordinary query validation.
	check := q
	check.Limit = 1
	if err := validate("query", &check); err != nil {
		return Result{}, nil, err
	}
	if q.Limit < 1 || q.Limit > 500 || len(q.Columns) == 0 || q.GroupBy != "" ||
		s.Portal != q.Portal || s.DatasetID != q.DatasetID || q.ResourceID == "" && s.Route != "socrata" ||
		!slices.ContainsFunc(s.Options, func(v Request) bool {
			return v.Portal == q.Portal && v.DatasetID == q.DatasetID && v.ResourceID == q.ResourceID
		}) {
		return Result{}, nil, fail("invalid_request", "expected a catalogue resource, projection and a page of 1 to 500 rows")
	}
	if len(q.Filters) != 0 {
		switch s.Route {
		case "socrata":
			for name := range q.Filters {
				if !slices.Contains(q.Columns, name) {
					return Result{}, nil, fail("invalid_request", "include Socrata filter fields in the projection for exact verification")
				}
			}
		case "ckan_datastore":
			// ckanRows verifies exact matches before projecting records.
		default:
			return Result{}, nil, fail("invalid_request", "unsupported expanded filter route")
		}
	}
	if len(s.Metadata) == 0 || len(s.Metadata) > maxResponse || s.MetadataSource.Extract != nil || !permitted(q.Portal, s.MetadataSource.URL) {
		return Result{}, nil, fail("digest_mismatch", "invalid catalogue metadata")
	}
	var sources []Source
	var body []byte
	fetch := func(ctx context.Context, raw string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !permitted(q.Portal, raw) {
			return nil, fail("unsupported_endpoint", "unapproved portal endpoint")
		}
		if len(sources) == 0 {
			p := payload{s.MetadataSource, s.Metadata}
			if raw != p.URL {
				p.Extract = &Extract{SHA256: snapshot.Hash(p.Data), Bytes: len(p.Data)}
			}
			if !validInputPayload(q, raw, p, true) || !s.MatchesSource(p.Source) {
				return nil, fail("digest_mismatch", "invalid catalogue metadata")
			}
			sources = append(sources, p.Source)
			return p.Data, nil
		}
		if len(sources) != 1 || !expandedEndpoint(s, raw) {
			return nil, fail("unsupported_endpoint", "expected a single page from the catalogue data API")
		}
		p, err := read(ctx, raw)
		if err != nil {
			return nil, err
		}
		if len(p.Data) > maxResponse {
			return nil, fail("budget_exceeded", "portal response budget exceeded")
		}
		if p.ResolvedURL != "" || !validInputPayload(q, raw, p, false) {
			return nil, fail("digest_mismatch", "invalid expanded page receipt")
		}
		sources = append(sources, p.Source)
		body = p.Data
		return body, nil
	}
	out, err := route(q.Portal)(ctx, "query", q, fetch)
	if err != nil {
		return Result{}, nil, err
	}
	if len(sources) != 2 || out.Mode != s.Route || len(out.Datasets) != 1 || out.Datasets[0].ID != q.DatasetID ||
		len(out.Rows) > q.Limit || out.More && len(out.Rows) != q.Limit {
		return Result{}, nil, fail("schema_changed", "inconsistent expanded page")
	}
	if s.Route == "socrata" && len(q.Filters) > 0 {
		if err := verifyExpandedFilters(body, out, q); err != nil {
			return Result{}, nil, err
		}
	}
	out.Version = "portal-expanded/v1"
	out.Request = q
	out.Portal = q.Portal
	out.Sources = sources
	if out.More && q.Offset+q.Limit <= 10000 {
		out.NextOffset = count(q.Offset + q.Limit)
	}
	return out, body, nil
}
