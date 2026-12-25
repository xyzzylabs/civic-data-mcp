package native

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

type DiffRequest struct {
	BeforeID     string   `json:"before_snapshot_id" jsonschema:"Local snapshot ID to treat as the baseline"`
	AfterID      string   `json:"after_snapshot_id" jsonschema:"Local snapshot ID from the same publisher and dataset"`
	KeyColumns   []string `json:"key_columns,omitempty" jsonschema:"Optional unique nonempty key. Defaults to matching profile keys, otherwise a multiset."`
	Multiset     bool     `json:"multiset,omitempty" jsonschema:"Ignore profile keys and compare full rows including repeats"`
	TrimKeySpace bool     `json:"trim_key_space,omitempty" jsonschema:"Explicitly trim leading and trailing whitespace in key fields only"`
}

type DiffSide struct {
	File            string   `json:"file"`
	DistributionID  string   `json:"distribution_id"`
	DeclaredMonth   string   `json:"declared_month,omitempty"`
	AccessDate      string   `json:"access_date"`
	SHA256          string   `json:"sha256"`
	Parser          string   `json:"parser"`
	Transform       string   `json:"transform"`
	Columns         []string `json:"columns"`
	DeclaredColumns []string `json:"declared_columns,omitempty"`
	TotalRows       int      `json:"total_rows"`
	AcceptedRows    int      `json:"accepted_rows"`
}

type DiffExample struct {
	Change         string   `json:"change"`
	BeforeRow      int      `json:"before_row,omitempty"`
	AfterRow       int      `json:"after_row,omitempty"`
	Key            []string `json:"key,omitempty"`
	ChangedColumns []string `json:"changed_columns,omitempty"`
}

type RowChanges struct {
	ComparedColumns []string      `json:"compared_columns"`
	Added           int           `json:"added"`
	Removed         int           `json:"removed"`
	Unchanged       int           `json:"unchanged"`
	Modified        *int          `json:"modified,omitempty"`
	Examples        []DiffExample `json:"examples,omitempty"`
}

type DiffResult struct {
	Version           string      `json:"version"`
	Request           DiffRequest `json:"request"`
	EvidenceID        string      `json:"evidence_id"`
	DatasetID         string      `json:"dataset_id"`
	Relationship      string      `json:"relationship"`
	Mode              string      `json:"mode"`
	Before            DiffSide    `json:"before"`
	After             DiffSide    `json:"after"`
	TotalRowsDelta    int         `json:"total_rows_delta"`
	AcceptedRowsDelta int         `json:"accepted_rows_delta"`
	SameSourceBytes   bool        `json:"same_source_bytes"`
	SameIndexBytes    bool        `json:"same_index_bytes"`
	ProcessingChanged bool        `json:"processing_changed"`
	SchemaChanged     bool        `json:"schema_changed"`
	AddedColumns      []string    `json:"added_columns,omitempty"`
	RemovedColumns    []string    `json:"removed_columns,omitempty"`
	Rows              *RowChanges `json:"rows,omitempty"`
	Warnings          []string    `json:"warnings"`
}

func DiffVersions(root string, q DiffRequest) (DiffResult, error) {
	r, err := diffReceipt(root, q)
	if err != nil {
		return DiffResult{}, err
	}
	return *r.Diff, nil
}

func diffSide(root, id string) (snapshot.Manifest, DiffSide, error) {
	m, index, err := snapshot.LoadIndex(root, id)
	if err != nil {
		return m, DiffSide{}, err
	}
	cols := strings.Split(m.Columns, ",")
	if m.Transform == tabular.Version || m.Transform == weather.Version {
		cols, err = tabular.Columns(m, index)
	}
	var declared []string
	if strings.Join(cols, ",") != m.Columns {
		declared = strings.Split(m.Columns, ",")
	}
	return m, DiffSide{DeclaredColumns: declared, File: m.Input.File, DistributionID: m.DistributionID, DeclaredMonth: m.DeclaredMonth, AccessDate: m.AccessDate,
		SHA256: m.Input.SHA256, Parser: m.Parser, Transform: m.Transform, Columns: cols, TotalRows: m.Clock.Total, AcceptedRows: m.Counts.Rows}, err
}

func diffReceipt(root string, q DiffRequest) (Receipt, error) {
	a, before, err := diffSide(root, q.BeforeID)
	if err != nil {
		return Receipt{}, err
	}
	b, after, err := diffSide(root, q.AfterID)
	if err != nil {
		return Receipt{}, err
	}
	if a.DatasetID == "" || a.DatasetID != b.DatasetID || a.Publisher != b.Publisher || a.Input.Synthetic != b.Input.Synthetic || (a.Profile == nil) != (b.Profile == nil) || (a.Profile != nil && a.Profile.City != b.Profile.City) {
		return Receipt{}, fail("invalid_request", "snapshots must identify the same dataset, publisher, origin and city")
	}
	// Some registered CKAN and Socrata catalogue records share their ID
	// with an observation table. Their row units cannot be compared.
	metadata := func(m snapshot.Manifest) bool {
		return strings.HasPrefix(m.Parser, "native-ckan/") || strings.HasPrefix(m.Parser, "native-socrata/")
	}
	if metadata(a) != metadata(b) {
		return Receipt{}, fail("invalid_request", "cannot compare catalogue metadata with observations")
	}
	if a.Profile != nil && len(a.Profile.KeyColumns) > 0 && slices.Equal(a.Profile.KeyColumns, b.Profile.KeyColumns) && !q.Multiset {
		if q.KeyColumns == nil {
			q.KeyColumns = a.Profile.KeyColumns
		} else if len(q.KeyColumns) == 0 {
			q.Multiset = true
		}
	}
	if len(q.KeyColumns) == 0 {
		q.KeyColumns = nil
	}
	encoded, err := json.Marshal(q)
	if err != nil || len(encoded) > 1400 || len(q.KeyColumns) > 16 || (q.TrimKeySpace && len(q.KeyColumns) == 0) || (q.Multiset && len(q.KeyColumns) > 0) {
		return Receipt{}, fail("invalid_request", "expected at most 16 key columns and a bounded request. Multiset mode cannot use or trim keys")
	}
	d := DiffResult{Version: "diff_versions/v1", Request: q, DatasetID: a.DatasetID, Before: before, After: after, Mode: "manifest",
		TotalRowsDelta: after.TotalRows - before.TotalRows, AcceptedRowsDelta: after.AcceptedRows - before.AcceptedRows,
		SameSourceBytes: a.Input.SHA256 == b.Input.SHA256, SameIndexBytes: a.IndexSHA256 == b.IndexSHA256,
		ProcessingChanged: a.Transform != b.Transform || a.Parser != b.Parser || !reflect.DeepEqual(a.Profile, b.Profile),
		SchemaChanged:     a.Columns != b.Columns || !slices.Equal(before.Columns, after.Columns),
		Warnings:          []string{"Direction follows the request. Access dates do not establish publication order."}}
	switch {
	case q.BeforeID == q.AfterID:
		d.Relationship = "same_snapshot"
	case a.DeclaredMonth != b.DeclaredMonth || a.DistributionID != b.DistributionID || a.Input.File != b.Input.File || a.Input.URL != b.Input.URL:
		d.Relationship = "different_editions"
		d.Warnings = append(d.Warnings, "Differences across editions may reflect period or scope changes. They do not establish corrections.")
	case d.SameSourceBytes:
		d.Relationship = "same_source_bytes"
	default:
		d.Relationship = "same_distribution_revision"
	}
	if d.ProcessingChanged {
		d.Warnings = append(d.Warnings, "Processing or source profiles differ. Count changes may be due to interpretation.")
	}
	var common []string
	for _, c := range before.Columns {
		if slices.Contains(after.Columns, c) {
			common = append(common, c)
		} else {
			d.RemovedColumns = append(d.RemovedColumns, c)
		}
	}
	for _, c := range after.Columns {
		if !slices.Contains(before.Columns, c) {
			d.AddedColumns = append(d.AddedColumns, c)
		}
	}
	// The two XEMA encodings project into the same six named fields.
	compatible := a.Transform == b.Transform && ((a.Transform == tabular.Version && a.Parser == b.Parser) || a.Transform == weather.Version)
	keyed := len(q.KeyColumns) > 0
	if keyed && !compatible {
		return Receipt{}, fail("unsupported_edition", "row keys require two comparable queryable source tables")
	}
	switch {
	case !compatible || (!keyed && (len(d.AddedColumns) > 0 || len(d.RemovedColumns) > 0)):
		d.Warnings = append(d.Warnings, "Manifest comparison only. No directly comparable full table projections.")
	default:
		if keyed {
			d.Mode = "keyed"
			d.Warnings = append(d.Warnings, "Key matches depend on the selected key columns. Modified rows compare shared fields only.")
		} else {
			d.Mode = "multiset"
			d.Warnings = append(d.Warnings, "Duplicate rows count separately. Without keys, a changed row appears as a removal and an addition.")
		}
		d.Rows, err = compareRows(root, q, common, before, after)
		if err != nil {
			return Receipt{}, err
		}
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return Receipt{}, err
	}
	digest := snapshot.Hash(raw)
	d.EvidenceID = "dif1." + base64.RawURLEncoding.EncodeToString(encoded) + "." + digest
	return Receipt{Version: "get_evidence/v1", EvidenceID: d.EvidenceID, ResultSHA256: digest,
		SnapshotID: q.BeforeID, Source: a, Additional: []snapshot.Snapshot{{ID: q.AfterID, Source: b}}, Diff: &d}, nil
}

func diffEvidence(root, id string) (Receipt, error) {
	encoded, digest, ok := strings.Cut(strings.TrimPrefix(id, "dif1."), ".")
	invalid := fail("evidence_unavailable", "invalid diff receipt")
	if !ok || len(id) > 2048 || !snapshot.DigestPattern.MatchString(digest) {
		return Receipt{}, invalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	var q DiffRequest
	if err != nil || json.Unmarshal(raw, &q) != nil {
		return Receipt{}, invalid
	}
	r, err := diffReceipt(root, q)
	if err != nil {
		return Receipt{}, err
	}
	if r.EvidenceID != id {
		return Receipt{}, invalid
	}
	return r, nil
}

// A row reference keeps large tables sortable without retaining a Go string
// header per cell. Unkeyed comparisons need only a digest and a row number.
type rowRef struct {
	identity           [sha256.Size]byte
	start, end, number int
}
type diffTable struct {
	refs []rowRef
	data []byte
}

func (t diffTable) row(r rowRef) []byte { return t.data[r.start:r.end] }

func diffTableRows(root, id string, side DiffSide, common []string, keys []int, trim bool) (diffTable, error) {
	var t diffTable
	m, index, raw, err := snapshot.LoadSource(root, id)
	if err != nil {
		return t, err
	}
	projection := make([]int, len(common))
	for i, c := range common {
		projection[i] = slices.Index(side.Columns, c)
	}
	row := make([]string, len(common))
	key := make([]string, len(keys))
	t.refs = make([]rowRef, 0, min(max(side.TotalRows, 0), 2500000))
	if len(keys) > 0 {
		t.data = make([]byte, 0, len(raw))
	}
	_, err = tabular.Visit(m, index, raw, func(src []string) error {
		if len(src) != len(side.Columns) {
			return fail("schema_changed", "source row width disagrees with table columns")
		}
		for i, j := range projection {
			row[i] = src[j]
		}
		r := rowRef{number: len(t.refs) + 1}
		identity := row
		if len(keys) > 0 {
			for i, j := range keys {
				if trim {
					row[j] = strings.TrimSpace(row[j])
				}
				if strings.TrimSpace(row[j]) == "" {
					return fail("ambiguous_key", fmt.Sprintf("%s has a blank key at row %d", side.File, r.number))
				}
				key[i] = row[j]
			}
			identity = key
			values, err := json.Marshal(row)
			if err != nil {
				return err
			}
			r.start = len(t.data)
			if r.start+len(values) > 128<<20 {
				return fail("budget_exceeded", "keyed comparison exceeds 128 MiB of projected cells per side")
			}
			t.data = append(t.data, values...)
			r.end = len(t.data)
		}
		b, err := json.Marshal(identity)
		if err != nil {
			return err
		}
		r.identity = sha256.Sum256(b)
		t.refs = append(t.refs, r)
		return nil
	})
	if err != nil {
		return t, err
	}
	slices.SortFunc(t.refs, func(a, b rowRef) int {
		if n := bytes.Compare(a.identity[:], b.identity[:]); n != 0 {
			return n
		}
		return a.number - b.number
	})
	if len(keys) > 0 {
		for i := 1; i < len(t.refs); i++ {
			if t.refs[i].identity == t.refs[i-1].identity {
				return t, fail("ambiguous_key", fmt.Sprintf("%s has repeated keys at rows %d and %d", side.File, t.refs[i-1].number, t.refs[i].number))
			}
		}
	}
	return t, nil
}

func compareRows(root string, q DiffRequest, common []string, before, after DiffSide) (*RowChanges, error) {
	var keys []int
	for _, k := range q.KeyColumns {
		i := slices.Index(common, k)
		if i < 0 || k == "" || slices.Contains(keys, i) {
			return nil, fail("invalid_request", "key columns must be distinct and present on both sides")
		}
		keys = append(keys, i)
	}
	a, err := diffTableRows(root, q.BeforeID, before, common, keys, q.TrimKeySpace)
	if err != nil {
		return nil, err
	}
	b, err := diffTableRows(root, q.AfterID, after, common, keys, q.TrimKeySpace)
	if err != nil {
		return nil, err
	}
	out := &RowChanges{ComparedColumns: common}
	if len(keys) > 0 {
		out.Modified = new(int)
	}
	for len(a.refs) > 0 || len(b.refs) > 0 {
		var ra, rb rowRef
		if len(a.refs) > 0 {
			ra = a.refs[0]
		}
		if len(b.refs) > 0 {
			rb = b.refs[0]
		}
		order := bytes.Compare(ra.identity[:], rb.identity[:])
		switch {
		case rb.number == 0 || (ra.number != 0 && order < 0):
			a.refs = a.refs[1:]
			out.Removed++
			if out.Removed <= 3 {
				out.example("removed", keys, ra.number, 0, a.row(ra), nil)
			}
		case ra.number == 0 || order > 0:
			b.refs = b.refs[1:]
			out.Added++
			if out.Added <= 3 {
				out.example("added", keys, 0, rb.number, nil, b.row(rb))
			}
		default:
			a.refs, b.refs = a.refs[1:], b.refs[1:]
			if bytes.Equal(a.row(ra), b.row(rb)) {
				out.Unchanged++
				continue
			}
			*out.Modified++
			if *out.Modified <= 3 {
				out.example("modified", keys, ra.number, rb.number, a.row(ra), b.row(rb))
			}
		}
	}
	return out, nil
}

func (r *RowChanges) example(change string, keys []int, before, after int, a, b []byte) {
	e := DiffExample{Change: change, BeforeRow: before, AfterRow: after}
	if len(keys) > 0 {
		// Values were encoded internally as JSON string arrays.
		var oldRow, newRow []string
		if a != nil {
			_ = json.Unmarshal(a, &oldRow)
		}
		if b != nil {
			_ = json.Unmarshal(b, &newRow)
		}
		row := oldRow
		if row == nil {
			row = newRow
		}
		n := 0
		for _, i := range keys {
			n += len(row[i])
			if n > 256 {
				e.Key = nil
				break
			}
			e.Key = append(e.Key, row[i])
		}
		if oldRow != nil && newRow != nil {
			for i, c := range r.ComparedColumns {
				if oldRow[i] != newRow[i] {
					e.ChangedColumns = append(e.ChangedColumns, c)
				}
			}
		}
	}
	r.Examples = append(r.Examples, e)
}
