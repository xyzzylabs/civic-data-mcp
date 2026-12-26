package portals

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
)

// ExpansionPage is a projection within the resource of a verified catalogue
// capture. It deliberately has no routing, URL, grouping or query parameters.
type ExpansionPage struct {
	Columns []string          `json:"columns"`
	Filters map[string]string `json:"filters,omitempty"`
	Limit   int               `json:"limit"`
	Offset  int               `json:"offset,omitempty"`
}

type ExpansionReceipt struct {
	CaptureID      string  `json:"capture_id"`
	Request        Request `json:"request"`
	MetadataSource Source  `json:"metadata_source"`
	URL            string  `json:"url"`
	DryRun         bool    `json:"dry_run"`
	SampleID       string  `json:"sample_id,omitempty"`
	Receipt        *Source `json:"receipt,omitempty"`
	Rows           int     `json:"rows"`
	More           bool    `json:"more"`
}

// ExpandOne asks the same adapter to construct the URL for both the offline
// preview and the one-page download. No live metadata reads are required.
func (e *Engine) ExpandOne(ctx context.Context, store, id string, page ExpansionPage, online bool) (ExpansionReceipt, error) {
	var read reader
	if online {
		read = e.download
	}
	return expandOne(ctx, store, id, page, read)
}

func expandOne(ctx context.Context, store, id string, page ExpansionPage, read reader) (ExpansionReceipt, error) {
	return expandOneInto(ctx, store, store, id, page, read)
}

func expandOneInto(ctx context.Context, store, output, id string, page ExpansionPage, read reader) (ExpansionReceipt, error) {
	s, err := ExpansionSeed(ctx, store, id)
	if err != nil {
		return ExpansionReceipt{}, err
	}
	// CKAN publishes the field list in DataStore, not in package_search.
	// Verify it against the pinned page before allowing even one live read.
	base, err := Replay(ctx, store, Lookup{ID: id})
	if err != nil {
		return ExpansionReceipt{}, err
	}
	q := Request{Portal: s.Portal, DatasetID: s.DatasetID, ResourceID: base.Request.ResourceID, Columns: page.Columns, Filters: page.Filters, Limit: page.Limit, Offset: page.Offset}
	if err := checkFields(base.Datasets[0].Fields, q); err != nil {
		return ExpansionReceipt{}, err
	}
	out := ExpansionReceipt{CaptureID: id, Request: q, MetadataSource: base.Sources[0], DryRun: read == nil}
	preview := errors.New("offline expansion preview")
	p, body, err := expanded(ctx, s, q, func(ctx context.Context, raw string) (payload, error) {
		out.URL = raw
		if read == nil {
			return payload{}, preview
		}
		return read(ctx, raw)
	})
	if err == preview {
		return out, nil
	}
	if err != nil {
		return ExpansionReceipt{}, err
	}
	out.Receipt = &p.Sources[1]
	out.Rows, out.More = len(p.Rows), p.More
	if out.Rows > 0 {
		out.SampleID, err = SaveSample(ctx, output, s, p, body)
		if err != nil {
			return ExpansionReceipt{}, err
		}
	}
	return out, nil
}

// SODA uses publisher types for equality. Reject coercions, ignored filters,
// and invalid lookahead rows instead of silently publishing a partial page.
func verifyExpandedFilters(body []byte, out Result, q Request) error {
	rows := out.Rows
	if out.More {
		// socrata removes its lookahead record from the projected result.
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		rows = nil
		if dec.Decode(&rows) != nil || len(rows) != q.Limit+1 {
			return fail("schema_changed", "invalid Socrata lookahead")
		}
	}
	checked, err := pageRows(rows, out.Datasets[0].Fields, Request{Limit: len(rows), Filters: q.Filters})
	if err != nil || len(checked.Rows) != len(rows) {
		return fail("schema_changed", "Socrata rows violate requested exact filters")
	}
	return nil
}
