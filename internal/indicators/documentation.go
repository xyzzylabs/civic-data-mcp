package indicators

import (
	"net/url"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
)

// SourceDocumentation is linked by host, stable ID and collection day.
// Keep source text out of tool results. The receipt and record hashes,
// field path and byte offsets locate each phrase in the local document.
type SourceDocumentation struct {
	Directory string                  `json:"directory_id,omitempty"`
	URL       string                  `json:"document_url,omitempty"`
	SHA       string                  `json:"document_sha256,omitempty"`
	Record    string                  `json:"record_sha256,omitempty"`
	Date      string                  `json:"access_date,omitempty"`
	Status    string                  `json:"status"`
	Parts     int                     `json:"text_fields"`
	Limited   bool                    `json:"limited,omitempty"`
	Hints     []DocHint               `json:"hints,omitempty"`
	Columns   map[string][]DocHint    `json:"column_hints,omitempty"`
	Upstream  []sourcedir.DatasetLink `json:"upstream_links,omitempty"`
}

func describeDocument(id string, receipt sourcedir.Receipt, r sourcedir.Row) *SourceDocumentation {
	d := &SourceDocumentation{Directory: id, URL: receipt.URL, SHA: receipt.SHA, Record: r.SHA, Date: receipt.AccessDate, Status: "no_text", Parts: len(r.Documentation), Limited: r.DocumentationLimited, Upstream: r.Upstream}
	if d.Parts == 0 {
		return d
	}
	d.Hints = extractDocHints(r.Documentation)
	d.Columns = extractColumnHints(r.Documentation)
	// Avoid returning arbitrarily wide publisher vocabularies. Do not select
	// a prefix of a column's evidence or discard competing phrases.
	count := 0
	for _, h := range d.Columns {
		count += len(h)
	}
	if count > 96 {
		d.Columns = nil
		d.Limited = true
	}
	d.Status = "no_hints"
	if len(d.Hints)+len(d.Columns) > 0 {
		d.Status = "hints"
	}
	return d
}
func (d *SourceDocumentation) status() string {
	if d == nil {
		return "unlinked"
	}
	return d.Status
}

type DocumentationInventory struct {
	ByStatus     map[string]int `json:"by_status"`
	Limited      int            `json:"limited"`
	WithUpstream int            `json:"with_upstream"`
	DatasetHints map[string]int `json:"dataset_hints,omitempty"`
	ColumnHints  map[string]int `json:"column_hints,omitempty"`
}

func (i *DocumentationInventory) count(d *SourceDocumentation) {
	increment(&i.ByStatus, d.status())
	if d == nil {
		return
	}
	if d.Limited {
		i.Limited++
	}
	if len(d.Upstream) > 0 {
		i.WithUpstream++
	}
	for _, h := range d.Hints {
		increment(&i.DatasetHints, h.Axis)
	}
	for _, col := range d.Columns {
		for _, h := range col {
			increment(&i.ColumnHints, h.Axis)
		}
	}
}

type AxisMatch struct {
	Axis   string `json:"axis"`
	Left   string `json:"left,omitempty"`
	Right  string `json:"right,omitempty"`
	Status string `json:"status"`
}
type DocComparison struct {
	Status string      `json:"status"`
	Axes   []AxisMatch `json:"axes,omitempty"`
}
type PairDocumentation struct {
	DocComparison
	LeftDirectory  string `json:"left_directory_id,omitempty"`
	RightDirectory string `json:"right_directory_id,omitempty"`
	Link           string `json:"upstream_relation,omitempty"`
	LeftField      string `json:"left_link_field,omitempty"`
	RightField     string `json:"right_link_field,omitempty"`
}

func specializes(general, specific string) bool {
	switch general {
	case "mean":
		return specific == "weighted_arithmetic_mean" || specific == "weighted_mean" || specific == "arithmetic_mean"
	case "weighted_mean", "arithmetic_mean":
		return specific == "weighted_arithmetic_mean"
	case "count":
		return specific == "distinct_count"
	}
	return false
}

func compareAxes(a, b []DocHint, limited bool) DocComparison {
	out := DocComparison{Status: "unknown"}
	if len(a)+len(b) == 0 && !limited {
		return out
	}
	for _, axis := range []string{"method", "operation", "grain", "scope", "quality", "denominator"} {
		get := func(h []DocHint) (string, bool) {
			var v string
			for _, x := range h {
				if x.Axis != axis {
					continue
				}
				if x.Ambiguous || v != "" && v != x.Value {
					return "", true
				}
				v = x.Value
			}
			return v, false
		}
		left, l := get(a)
		right, r := get(b)
		m := AxisMatch{Axis: axis, Left: left, Right: right}
		switch {
		case l || r:
			m.Status = "ambiguous"
			if out.Status != "conflicting_hints" {
				out.Status = "ambiguous"
			}
		case left == "" && right == "":
			continue
		case left == "" || right == "":
			m.Status = "one_sided"
			if out.Status == "unknown" {
				out.Status = "insufficient"
			}
		case axis == "operation" && (specializes(left, right) || specializes(right, left)):
			m.Status = "different_specificity"
			if out.Status == "unknown" {
				out.Status = "insufficient"
			}
		case left != right:
			m.Status = "different"
			out.Status = "conflicting_hints"
		default:
			m.Status = "same"
			if out.Status == "unknown" || out.Status == "insufficient" {
				out.Status = "shared_hints"
			}
		}
		out.Axes = append(out.Axes, m)
	}
	if limited && out.Status != "conflicting_hints" {
		out.Status = "incomplete"
	}
	return out
}

type docKey struct{ host, id string }
type docMarker struct {
	edition *Edition
	key     docKey
	d       *SourceDocumentation
	links   map[docKey]string
}

func indexDoc(s SemanticSource) docMarker {
	x := docMarker{d: s.Documentation, edition: s.Edition}
	host := s.Portal
	if s.indexed != nil {
		host = ""
		if u, err := url.Parse(s.URL); err == nil && u.Scheme == "https" && u.User == nil {
			host = strings.ToLower(u.Host)
		}
	}
	x.key = docKey{host, s.Dataset}
	if x.d != nil && len(x.d.Upstream) > 0 {
		x.links = map[docKey]string{}
		for _, v := range x.d.Upstream {
			x.links[docKey{v.Host, v.ID}] = v.Field
		}
	}
	return x
}
func (x docMarker) references(y docMarker) bool {
	return x.links[y.key] != "" || y.links[x.key] != ""
}
func matchDocs(a, b docMarker) *PairDocumentation {
	if a.d == nil && b.d == nil {
		return nil
	}
	if a.d == nil {
		a.d = &SourceDocumentation{}
	}
	if b.d == nil {
		b.d = &SourceDocumentation{}
	}
	m := PairDocumentation{LeftDirectory: a.d.Directory, RightDirectory: b.d.Directory,
		DocComparison: compareAxes(a.d.Hints, b.d.Hints, a.d.Limited || b.d.Limited || a.d.Status == "conflict" || b.d.Status == "conflict"),
		LeftField:     a.links[b.key], RightField: b.links[a.key]}
	switch {
	case m.LeftField != "" && m.RightField != "":
		m.Link = "mutual_reference"
	case m.LeftField != "":
		m.Link = "left_references_right"
	case m.RightField != "":
		m.Link = "right_references_left"
	default:
		// Keep intersections deterministic even with multiple referenced IDs.
		for _, link := range a.d.Upstream {
			if other := b.links[docKey{link.Host, link.ID}]; other != "" {
				m.Link = "shared_reference"
				m.LeftField = link.Field
				m.RightField = other
				break
			}
		}
	}
	return &m
}

func columnDocs(a, b docMarker, left, right string) *DocComparison {
	var x, y []DocHint
	if a.d != nil {
		x = a.d.Columns[left]
	}
	if b.d != nil {
		y = b.d.Columns[right]
	}
	if len(x)+len(y) == 0 {
		return nil
	}
	m := compareAxes(x, y, a.d != nil && a.d.Limited || b.d != nil && b.d.Limited)
	return &m
}

func docStatus(p Pair) string {
	if p.Documentation == nil {
		return "unknown"
	}
	return p.Documentation.Status
}
func docStatusChoices() []any {
	return []any{"unknown", "shared_hints", "conflicting_hints", "ambiguous", "incomplete", "insufficient"}
}

func (d *SourceDocumentation) hasAxis(axis string) bool {
	if axis == "" {
		return true
	}
	if d == nil {
		return false
	}
	has := func(h DocHint) bool { return h.Axis == axis }
	if slices.ContainsFunc(d.Hints, has) {
		return true
	}
	for _, column := range d.Columns {
		if slices.ContainsFunc(column, has) {
			return true
		}
	}
	return false
}
