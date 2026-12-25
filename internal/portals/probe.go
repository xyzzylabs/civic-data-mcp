package portals

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Attempt records the actual data URL even for a rejected or empty response.
type Attempt struct {
	Request   Request  `json:"request"`
	CheckedAt string   `json:"checked_at"`
	URLs      []string `json:"urls"`
	Sources   []Source `json:"sources,omitempty"`
	Code      string   `json:"code"`
	Detail    string   `json:"detail,omitempty"`
	CaptureID string   `json:"capture_id,omitempty"`
	// A failed FGC file request needs the preceding file descriptor to
	// reconstruct the route offline. Successful captures already include it.
	FGCRecord []byte `json:"fgc_record,omitempty"`
}

func (e *Engine) Probe(ctx context.Context, store string, s Seed, q Request, wait func(context.Context) error) Attempt {
	return probe(ctx, store, s, q, func(ctx context.Context, raw string) (payload, error) {
		if err := wait(ctx); err != nil {
			return payload{}, err
		}
		return e.download(ctx, raw)
	})
}

func probe(ctx context.Context, store string, s Seed, q Request, read reader) Attempt {
	a := Attempt{Request: q, CheckedAt: time.Now().UTC().Format(time.RFC3339)}
	first := true
	var record []byte
	out, in, err := execute(ctx, "query", q, func(ctx context.Context, raw string) (payload, error) {
		if first && len(s.Metadata) > 0 {
			first = false
			p := payload{s.MetadataSource, s.Metadata}
			if raw != p.URL {
				p.Extract = &Extract{SHA256: snapshot.Hash(p.Data), Bytes: len(p.Data)}
			}
			if !validInputPayload(q, raw, p, true) {
				return payload{}, fail("digest_mismatch", "invalid catalogue metadata")
			}
			a.Sources = append(a.Sources, p.Source)
			return p, nil
		}
		first = false
		a.URLs = append(a.URLs, raw)
		p, err := read(ctx, raw)
		if err == nil {
			if spec, ok := rtSpec(q.Portal, q.DatasetID); ok && q.Portal == "fgc" && raw == fgcRecordURL(spec) {
				record = p.Data
			}
			a.Sources = append(a.Sources, p.Source)
		}
		return p, err
	})
	if err == nil {
		out, err = save(store, out, in)
	}
	if err != nil {
		if len(a.URLs) == 2 {
			a.FGCRecord = record
		}
		a.Code = "fetch_failed"
		a.Detail = "could not read public data"
		if x, ok := err.(*snapshot.Error); ok {
			a.Code = x.Code
			a.Detail = x.Message
		}
		return a
	}
	a.CaptureID = out.CaptureID
	a.Code = "sampled"
	if len(out.Rows) == 0 {
		a.Code = "empty"
	}
	return a
}

func validInputPayload(q Request, raw string, p payload, first bool) bool {
	if _, err := time.Parse(time.DateOnly, p.AccessDate); err != nil {
		return false
	}
	if p.Extract == nil {
		return p.URL == raw && p.Bytes == len(p.Data) && snapshot.Hash(p.Data) == p.SHA256
	}
	if !first || !snapshot.DigestPattern.MatchString(p.SHA256) || p.Bytes <= 0 || p.Extract.Bytes != len(p.Data) || p.Extract.SHA256 != snapshot.Hash(p.Data) {
		return false
	}
	if q.Portal == "generalitat" {
		return raw == sodaBase+"/api/views/"+q.DatasetID+".json" && strings.HasPrefix(p.URL, sodaBase+"/api/catalog/v1?domains="+socrataHost+"&only=datasets&limit=500&offset=")
	}
	if odsHosts[q.Portal] != "" {
		return validODSExtract(q, raw, p)
	}
	site, ok := ckanSites[q.Portal]
	return ok && raw == site+"/api/3/action/package_show?id="+q.DatasetID && p.URL == site+"/api/3/action/package_search?rows=1000&sort=name%20asc"
}

// MatchesSource binds a replay to the exact catalogue used for the sweep.
func (s Seed) MatchesSource(src Source) bool {
	if src.ResolvedURL != "" || src.URL != s.MetadataSource.URL || src.AccessDate != s.MetadataSource.AccessDate || src.SHA256 != s.MetadataSource.SHA256 || src.Bytes != s.MetadataSource.Bytes {
		return false
	}
	if src.Extract == nil {
		return s.Portal == "diba" && src.SHA256 == snapshot.Hash(s.Metadata)
	}
	return src.Extract.Bytes == len(s.Metadata) && src.Extract.SHA256 == snapshot.Hash(s.Metadata)
}

// Schema returns a metadata-only page for failed Socrata row probes.
// The published column list is still available from the saved census.
func (s Seed) Schema() (Result, error) {
	if s.Portal != "generalitat" {
		return Result{}, fail("invalid_request", "no saved field list")
	}
	q := Request{Portal: s.Portal, DatasetID: s.DatasetID, Limit: math.MaxInt}
	out, err := socrata(context.Background(), "describe", q, func(context.Context, string) ([]byte, error) { return s.Metadata, nil })
	out.Portal = s.Portal
	return out, err
}

// MatchesFailure verifies the route without claiming to reproduce a network
// failure. Replay the pinned seed and any intermediate FGC file descriptor.
// Never fetch a URL supplied by the journal.
func (s Seed) MatchesFailure(ctx context.Context, a Attempt) bool {
	end := len(a.URLs)
	if end < 1 || end > 2 || len(a.Sources) < end || len(a.Sources) > end+1 || !s.MatchesSource(a.Sources[0]) || (end == 2) != (len(a.FGCRecord) > 0) {
		return false
	}
	matched := false
	step := 0
	probe(ctx, "", s, a.Request, func(ctx context.Context, raw string) (payload, error) {
		if step >= end || a.URLs[step] != raw {
			return payload{}, fail("offline", "unexpected route")
		}
		step++
		if step < end {
			spec, ok := rtSpec(s.Portal, s.DatasetID)
			p := payload{a.Sources[step], a.FGCRecord}
			if !ok || s.Portal != "fgc" || raw != fgcRecordURL(spec) || !validInputPayload(a.Request, raw, p, false) {
				return payload{}, fail("offline", "invalid FGC record")
			}
			return p, nil
		}
		matched = true
		if len(a.Sources) > end {
			p := a.Sources[end]
			_, err := time.Parse(time.DateOnly, p.AccessDate)
			matched = matched && p.URL == raw && p.Bytes >= 0 && p.Bytes <= maxResponse && p.Extract == nil && snapshot.DigestPattern.MatchString(p.SHA256) && err == nil && (p.ResolvedURL == "" || validFileLocation(ctx, raw, p.ResolvedURL))
		}
		return payload{}, fail("offline", "route check only")
	})
	return matched
}
