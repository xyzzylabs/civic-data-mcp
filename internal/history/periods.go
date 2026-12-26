package history

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

// Period describes the documented naming interval of a former spelling.
// Neither the replacement nor the date of a newspaper establishes its start.
type Period struct {
	From       string `json:"valid_from,omitempty"`
	Until      string `json:"valid_until,omitempty"`
	URL        string `json:"period_url,omitempty"`
	AccessDate string `json:"period_access_date,omitempty"`
	Basis      string `json:"period_basis,omitempty"`
	Note       string `json:"period_note,omitempty"`
}

func (v *rename) period() *Period {
	if v.From == "" && v.Until == "" && v.Note == "" {
		return nil
	}
	return &v.Period
}

// A year-only boundary is an uncertain day within the year. An interval
// cannot be positively confirmed with either endpoint missing.
func (p *Period) status(day string) string {
	if p == nil {
		return "unknown"
	}
	fromLo, _ := boundary(p.From, false)
	fromHi, _ := boundary(p.From, true)
	endLo, _ := boundary(p.Until, false)
	endHi, _ := boundary(p.Until, true)
	switch {
	case fromLo != "" && day < fromLo || endHi != "" && day >= endHi:
		return "outside"
	case fromHi != "" && endLo != "" && day >= fromHi && day < endLo:
		return "inside"
	default:
		return "unknown"
	}
}

type NameRequest struct {
	Street string `json:"street,omitempty" jsonschema:"Exact former name, current name or six-digit Barcelona codi_via. Returns the related spellings."`
	AsOf   string `json:"as_of,omitempty" jsonschema:"ISO day. Annotate each former spelling against its own documented interval."`
	Status string `json:"status,omitempty" jsonschema:"Filter with as_of. Unknown includes incomplete and uncertain intervals."`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}
type NameEntry struct {
	Code       string  `json:"code"`
	Former     string  `json:"former"`
	Current    string  `json:"current"`
	URL        string  `json:"url"`
	AccessDate string  `json:"access_date"`
	Period     *Period `json:"period,omitempty"`
	Status     string  `json:"status,omitempty"`
}
type Names struct {
	Rows     []NameEntry `json:"rows"`
	AsOf     string      `json:"as_of,omitempty"`
	Total    int         `json:"total"`
	WithBoth int         `json:"both_boundaries"`
	WithOne  int         `json:"one_boundary"`
	Next     *int        `json:"next_offset,omitempty"`
	Note     string      `json:"note"`
}

func NamesTool() module.Tool {
	return contracts.Contextual("lookup_street_names", "Look up documented former Barcelona street and public-space names, sources, inclusive start and exclusive end. Compare each spelling with an optional day. Offline.", lookupNames, func(_ string, s *jsonschema.Schema) {
		s.Properties["as_of"].Pattern = "^[0-9]{4}-[0-9]{2}-[0-9]{2}$"
		s.Properties["status"].Enum = []any{"inside", "outside", "unknown"}
		zero := 0.
		s.Properties["offset"].Minimum = &zero
	})
}
func lookupNames(ctx context.Context, _ string, q NameRequest) (Names, error) {
	if q.Limit == 0 {
		q.Limit = 10
	}
	key := catalog.Normalize(q.Street)
	if q.Offset < 0 || q.Limit < 1 || q.Limit > 20 || q.Street != "" && key == "" || q.Status != "" && (q.AsOf == "" || !slices.Contains([]string{"inside", "outside", "unknown"}, q.Status)) {
		return Names{}, invalid("invalid street period filters")
	}
	if q.AsOf != "" {
		if d, err := time.Parse(time.DateOnly, q.AsOf); err != nil || d.Year() == 0 {
			return Names{}, invalid("expected valid as_of day")
		}
	}
	var rows []rename
	if err := json.Unmarshal(streetNames, &rows); err != nil {
		return Names{}, err
	}
	codes := map[string]bool{"034308": key == "la rambla"}
	for _, v := range rows {
		if key == v.Code || key == catalog.Normalize(v.Former) || key == catalog.Normalize(v.Current) {
			codes[v.Code] = true
		}
	}
	out := Names{Rows: []NameEntry{}, AsOf: q.AsOf, Note: "Former names only. Inclusive start and exclusive end. Year-only bounds have uncertain days. Unknown boundaries do not imply continuous use. Section changes and everyday usage can differ from official names."}
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return Names{}, err
		}
		v := &rows[i]
		if key != "" && !codes[v.Code] {
			continue
		}
		p := v.period()
		status := ""
		if q.AsOf != "" {
			status = p.status(q.AsOf)
		}
		if q.Status != "" && q.Status != status {
			continue
		}
		if p != nil {
			if p.From != "" && p.Until != "" {
				out.WithBoth++
			} else if p.From != "" || p.Until != "" {
				out.WithOne++
			}
		}
		if out.Total >= q.Offset && len(out.Rows) < q.Limit {
			out.Rows = append(out.Rows, NameEntry{v.Code, v.Former, v.Current, v.URL, v.AccessDate, p, status})
		}
		out.Total++
	}
	if next := q.Offset + len(out.Rows); next < out.Total {
		out.Next = &next
	}
	return out, nil
}

// StreetMatcher resolves a search key once. Newspapers can then match an
// earlier or later name without asserting that the page describes that era.
type StreetMatcher struct {
	index    *streetIndex
	code     string
	registry map[string]registerRow
}
type StreetEvidence struct {
	Entity      Entity     `json:"entity"`
	Status      string     `json:"status_on_issue_date"`
	RegisterRow int        `json:"register_row,omitempty"`
	Register    *Reference `json:"register,omitempty"`
	Start       int        `json:"start_byte"`
	End         int        `json:"end_byte"`
}

func NewStreetMatcher(root, name string) (*StreetMatcher, error) {
	regs, err := loadReferences(root)
	if err != nil {
		return nil, err
	}
	x, err := newStreetIndex(regs.streets)
	if err != nil {
		return nil, err
	}
	key := catalog.Normalize(name)
	code := x.names[key].Code
	if len(key) == 6 && strings.Trim(key, "0123456789") == "" {
		code = key
	}
	return &StreetMatcher{x, code, regs.streets}, nil
}

func (m *StreetMatcher) Match(text, day string) (StreetEvidence, bool) {
	if m.code == "" {
		return StreetEvidence{}, false
	}
	var result StreetEvidence
	m.index.visit("newspaper_text", text, func(e Entity, start int) bool {
		if e.Code != m.code {
			return true
		}
		result = StreetEvidence{Entity: e, Status: e.Period.status(day), RegisterRow: m.registry[e.Code].row, Start: start, End: start + len(e.Text)}
		if result.RegisterRow != 0 {
			ref := references[0]
			ref.Installed = true
			result.Register = &ref
		}
		return false
	})
	return result, result.Entity.Code != ""
}
