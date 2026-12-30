package main

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fieldprofile"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/resources"
)

// FieldAudit keeps the two receipts separate. Matching leading keys and
// totals do not establish that the earlier field values are still current.
type FieldAudit struct {
	Schema    string `json:"schema"`
	Catalog   string `json:"catalog_sha256"`
	Replay    string `json:"replay_sha256"`
	Requested int    `json:"requested"`
	Profiled  int    `json:"profiled"`
	fieldprofile.Counts
	Items      []fieldItem  `json:"items"`
	Issues     []fieldIssue `json:"issues"`
	FlaggedIDs []string     `json:"flagged_ids"`
}

type fieldItem struct {
	DatasetID         string               `json:"dataset_id"`
	ResourceID        string               `json:"resource_id"`
	CaptureID         string               `json:"capture_id"`
	SampleAccessDate  string               `json:"sample_access_date"`
	SampleRequestedAt string               `json:"sample_requested_at,omitempty"`
	SampleSHA256      string               `json:"sample_response_sha256,omitempty"`
	KeyRequestedAt    string               `json:"key_requested_at"`
	KeySHA256         string               `json:"key_response_sha256"`
	KeyCheck          string               `json:"key_check"`
	SampleTotal       *int                 `json:"sample_total"`
	KeyTotal          *int                 `json:"key_total"`
	TotalCheck        string               `json:"total_check"`
	Profile           fieldprofile.Summary `json:"profile"`
}

type fieldIssue struct {
	DatasetID  string `json:"dataset_id"`
	ResourceID string `json:"resource_id"`
	Problem    string `json:"problem"`
}

// Called after dataStore has validated the complete two-key response.
// Keep the actual IDs in memory only. Estimated totals are not comparable.
func fieldKeyIDs(b []byte) ([]int, int) {
	var v struct {
		Result struct {
			Records []struct {
				ID int `json:"_id"`
			}
			Total     int
			Estimated bool `json:"total_was_estimated"`
			Truncated bool `json:"records_truncated"`
		}
	}
	if json.Unmarshal(b, &v) != nil || v.Result.Truncated {
		return nil, -1
	}
	var keys []int
	for _, r := range v.Result.Records {
		keys = append(keys, r.ID)
	}
	if v.Result.Estimated {
		return keys, -1
	}
	return keys, v.Result.Total
}

func fieldAudit(store string, out report, replayJSON []byte) (FieldAudit, error) {
	var replay resources.ReplayReport
	if store == "" || digest(replayJSON) != out.Replay || !jsoncheck.UniqueJSON(replayJSON) || json.Unmarshal(replayJSON, &replay) != nil || replay.Version != "resource-replay/v1" || len(replay.Rows) != len(out.Rows) || len(out.Rows) < 1 || len(out.Rows) > 1000 {
		return FieldAudit{}, invalid
	}
	// Check the native resource replay seal as well as the exact file pin.
	seal := replay.Digest
	replay.Digest = ""
	raw, err := json.Marshal(replay)
	if err != nil || digest(raw) != seal {
		return FieldAudit{}, invalid
	}

	a := newFieldAudit(out)
	for i, row := range out.Rows {
		s := replay.Rows[i]
		if s.DatasetID != row.ID {
			return FieldAudit{}, invalid
		}
		if row.Level != "row_keys" {
			continue
		}
		a.Requested++

		if s.Status != "sample_checked" || row.Prior != s.Status || !s.PublisherListsResource || s.ResourceID != row.Selected || row.Original != row.Selected || !uuid.MatchString(row.Selected) || !snapshot.DigestPattern.MatchString(s.CaptureID) {
			a.flag(row, "unmatched_sample")
			continue
		}
		page, err := portals.Replay(context.Background(), store, portals.Lookup{ID: s.CaptureID})
		if err != nil {
			if e, ok := err.(*snapshot.Error); ok && e.Code == "capture_not_found" {
				a.flag(row, "capture_not_found")
			} else {
				return FieldAudit{}, err
			}
			continue
		}
		a.addPage(row, s, page, receipt{})
	}
	return a.finish(), nil
}

func newFieldAudit(out report) FieldAudit {
	return FieldAudit{Schema: "bcn-field-audit/v1", Catalog: out.Catalog, Replay: out.Replay, Items: []fieldItem{}, Issues: []fieldIssue{}, FlaggedIDs: []string{}, Counts: fieldprofile.Counts{Types: map[string]int{}}}
}

func (a *FieldAudit) flag(row observation, problem string) {
	a.Issues = append(a.Issues, fieldIssue{row.ID, row.Selected, problem})
	a.FlaggedIDs = append(a.FlaggedIDs, row.ID)
}

func (a *FieldAudit) addPage(row observation, s resources.Sample, page portals.Result, fresh receipt) {
	item, problem := matchFields(page, s, row.Attempts)
	if problem != "" {
		a.flag(row, problem)
		return
	}
	item.SampleRequestedAt = fresh.At
	item.SampleSHA256 = fresh.SHA
	if item.KeyCheck != "match" {
		a.flag(row, "key_mismatch")
	}
	if item.TotalCheck != "match" {
		a.flag(row, "total_"+item.TotalCheck)
	}
	if item.Profile.NonemptyFields == 0 {
		a.flag(row, "no_substantive_values")
	}
	a.Profiled++
	a.Counts.Add(item.Profile.Counts)
	a.Items = append(a.Items, item)
}

func (a FieldAudit) finish() FieldAudit {
	slices.Sort(a.FlaggedIDs)
	a.FlaggedIDs = slices.Compact(a.FlaggedIDs)
	return a
}

func matchFields(p portals.Result, s resources.Sample, attempts []attempt) (fieldItem, string) {
	q := p.Request
	if p.CaptureID != s.CaptureID || p.Portal != "barcelona" || q.Portal != p.Portal || p.Mode != "ckan_datastore" || q.DatasetID != s.DatasetID || q.ResourceID != s.ResourceID || len(p.Datasets) != 1 || p.Datasets[0].ID != s.DatasetID {
		return fieldItem{}, "capture_identity_mismatch"
	}
	d := p.Datasets[0]
	if len(d.Resources) != 1 || d.Resources[0].ID != s.ResourceID || d.Resources[0].Mode != p.Mode {
		return fieldItem{}, "resource_mismatch"
	}
	if len(q.Columns) != 0 || len(q.Filters) != 0 || q.Offset != 0 || len(p.Rows) == 0 || len(p.Rows) != s.Rows || p.More != s.More {
		return fieldItem{}, "sample_page_mismatch"
	}
	if _, err := time.Parse(time.DateOnly, s.AccessDate); err != nil || len(p.Sources) != 2 || p.Sources[1].AccessDate != s.AccessDate {
		return fieldItem{}, "sample_date_mismatch"
	}
	i := slices.IndexFunc(attempts, func(a attempt) bool { return a.ID == s.ResourceID && a.Level == "row_keys" && a.Via == "datastore" })
	if i < 0 {
		return fieldItem{}, "missing_key_page"
	}
	a := attempts[i]
	if len(a.Receipts) != 1 || a.Observed < 1 || a.Observed > 2 || len(a.keyIDs) != a.Observed {
		return fieldItem{}, "invalid_key_page"
	}
	r := a.Receipts[0]
	if _, err := time.Parse(time.RFC3339, r.At); err != nil || !r.Complete || r.Problem != "" || r.URL != dataURL(s.ResourceID) || !snapshot.DigestPattern.MatchString(r.SHA) {
		return fieldItem{}, "invalid_key_receipt"
	}
	var keys []int
	prev := int64(0)
	for _, row := range p.Rows {
		id, ok := row["_id"].(json.Number)
		n, err := id.Int64()
		if !ok || err != nil || n <= prev || int64(int(n)) != n {
			return fieldItem{}, "invalid_sample_keys"
		}
		prev = n
		if len(keys) < 2 {
			keys = append(keys, int(n))
		}
	}
	item := fieldItem{DatasetID: s.DatasetID, ResourceID: s.ResourceID, CaptureID: s.CaptureID, SampleAccessDate: s.AccessDate, KeyRequestedAt: r.At, KeySHA256: r.SHA, KeyCheck: "match", SampleTotal: p.Total, TotalCheck: "unknown", Profile: fieldprofile.Profile(p.Rows)}
	if !slices.Equal(keys, a.keyIDs) {
		item.KeyCheck = "mismatch"
	}
	if a.keyTotal >= 0 {
		item.KeyTotal = &a.keyTotal
	}
	if p.Total != nil && item.KeyTotal != nil {
		item.TotalCheck = "match"
		if *p.Total != a.keyTotal {
			item.TotalCheck = "mismatch"
		}
	}
	declared := map[string]string{}
	for _, field := range d.Fields {
		declared[field.Name] = field.Type
	}
	item.Profile.SetDeclaredTypes(declared)
	return item, ""
}
