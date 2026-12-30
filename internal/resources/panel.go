package resources

import (
	"cmp"
	"context"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/annualtable"
)

// A series names one reviewed geographic vocabulary, population and method.
// Never infer comparable territories or units from a matching column title.
type PanelQuery struct {
	IndexID  string   `json:"index_id"`
	Series   string   `json:"series,omitempty" jsonschema:"Exact reviewed series. If omitted use the only matching series, or return choices."`
	Language string   `json:"answer_language,omitempty"`
	From     int      `json:"from_year"`
	To       int      `json:"to_year"`
	Groups   []string `json:"groups" jsonschema:"Exact geographic or group keys, in output order."`
	Measures []string `json:"measures" jsonschema:"Exact annual count measures, in output order."`
	Offset   int      `json:"offset,omitempty"`
	Limit    int      `json:"limit,omitempty"`
}
type Answer struct {
	Text       string     `json:"answer_text"`
	NextAction string     `json:"next_action"`
	Choices    []string   `json:"series_choices,omitempty"`
	Version    string     `json:"version"`
	Request    PanelQuery `json:"request"`
	Status     string     `json:"status"`
	Steps      []string   `json:"steps"`
	Sources    []Source   `json:"sources"`
	Coverage   Coverage   `json:"coverage"`
	Issues     []string   `json:"issues"`
	Rows       []Cell     `json:"rows"`
	Next       *int       `json:"next_offset,omitempty"`
	Note       string     `json:"note"`
	Digest     string     `json:"result_sha256,omitempty"`
}
type Coverage struct {
	Unassessed int `json:"unassessed"`
	Requested  int `json:"requested"`
	Observed   int `json:"observed"`
	Empty      int `json:"empty"`
	Missing    int `json:"missing"`
	Conflicts  int `json:"conflicts"`
}
type Source struct {
	Catalog    string   `json:"catalog"`
	DatasetID  string   `json:"dataset_id"`
	ResourceID string   `json:"resource_id"`
	RequestKey string   `json:"request_sha256"`
	State      string   `json:"state"`
	Reasons    []string `json:"reasons,omitempty"`
	Capture    *Capture `json:"capture,omitempty"`
	Matched    int      `json:"matching_records"`
}
type Cell struct {
	Year     int        `json:"year"`
	Group    string     `json:"group"`
	Measure  string     `json:"measure"`
	Unit     string     `json:"unit,omitempty"`
	State    string     `json:"state"`
	Value    *int       `json:"value"`
	Evidence []Evidence `json:"evidence"`
}
type Evidence struct {
	Source  int                 `json:"source" jsonschema:"Zero-based index in sources."`
	FileSHA string              `json:"file_sha256"`
	Record  annualtable.Locator `json:"record"`
	Unit    string              `json:"unit"`
	Value   *int                `json:"value"`
}
type candidate struct {
	catalog, dataset string
	r                *Resource
}

func (v *inventory) candidates(q PanelQuery) ([]candidate, error) {
	if (q.Series != "" && !token.MatchString(q.Series)) || !distinct(q.Groups, 32) || !distinct(q.Measures, 16) || q.From < 1900 || q.To > 2100 || q.To < q.From || q.size() > 4096 {
		return nil, invalid("expected one series, 1..32 groups, 1..16 measures, 1900..2100 and at most 4096 cells")
	}
	if _, _, err := page(q.Offset, q.Limit, q.size()); err != nil {
		return nil, err
	}
	var list []candidate
	for _, p := range v.publisher {
		for i := range p.data.Resources {
			r := &p.data.Resources[i]
			a := r.Annual
			if a != nil && (q.Series == "" || a.Series == q.Series) && slices.ContainsFunc(a.Measures, func(m Measure) bool { return slices.Contains(q.Measures, m.Name) }) {
				list = append(list, candidate{p.catalog.ID, p.data.ID, r})
			}
		}
	}
	slices.SortFunc(list, func(a, b candidate) int {
		if n := cmp.Compare(a.dataset, b.dataset); n != 0 {
			return n
		}
		return cmp.Compare(a.r.ID, b.r.ID)
	})
	return list, nil
}
func (q PanelQuery) size() int { return (q.To - q.From + 1) * len(q.Groups) * len(q.Measures) }
func (c candidate) source(state string) Source {
	return Source{Catalog: c.catalog, DatasetID: c.dataset, ResourceID: c.r.ID, RequestKey: requestKey(c.r.URL), State: state, Capture: c.r.Capture}
}
func project(r *Resource, raw []byte) (annualtable.Panel, error) {
	a := r.Annual
	q := annualtable.Selection{Year: a.Year, Group: a.Group, Metric: a.Metric, Value: a.Value}
	for _, m := range a.Measures {
		q.Select = append(q.Select, m.Name)
	}
	return annualtable.ProjectValidated(string(raw), q)
}
func same(a, b *int) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
func answer(ctx context.Context, root string, q PanelQuery) (Answer, error) {
	v, err := load(ctx, root, q.IndexID)
	if err != nil {
		return Answer{}, err
	}
	return v.answer(ctx, q)
}

func (v *inventory) answer(ctx context.Context, q PanelQuery) (Answer, error) {
	list, err := v.candidates(q)
	if err != nil {
		return Answer{}, err
	}
	out := Answer{Version: "annual-answer/v1", Request: q, Steps: []string{"match_series", "verify_files", "validate_columns_and_counts", "join_year_group_measure", "check_requested_cells"}, Sources: []Source{}, Issues: []string{}}
	out.Coverage.Requested = q.size()
	for _, c := range list {
		if !slices.Contains(out.Choices, c.r.Annual.Series) {
			out.Choices = append(out.Choices, c.r.Annual.Series)
		}
	}
	slices.Sort(out.Choices)
	if len(out.Choices) > 1 {
		out.Status = "blocked"
		out.Issues = []string{"ambiguous_series"}
		out.Rows = []Cell{}
		out.Coverage.Unassessed = q.size()
		out.summarize()
		out.Digest = seal(out)
		return out, nil
	}
	type key struct {
		year          int
		group, metric string
	}
	hits := map[key][]Evidence{}
	units := map[string]string{}
	badUnits := map[string]bool{}
	for _, c := range list {
		if err := ctx.Err(); err != nil {
			return Answer{}, err
		}
		r := c.r
		f := v.file(r)
		i := len(out.Sources)
		out.Sources = append(out.Sources, c.source(f.State))
		s := &out.Sources[i]
		if f.State != "file_checked" {
			if f.Check != nil {
				s.Reasons = f.Check.Reasons
			}
			if f.State == "metadata" && f.CanAcquire {
				s.State = "acquisition_available"
			}
			continue
		}
		panel, err := project(r, v.files[r.Capture.SHA])
		if err != nil {
			s.State = "invalid_annual_table"
			continue
		}
		s.State = "no_matching_rows"
		for _, row := range panel.Rows {
			if row.Year < q.From || row.Year > q.To || !slices.Contains(q.Groups, row.Group) {
				continue
			}
			for j, m := range r.Annual.Measures {
				if row.Evidence[j] == nil || !slices.Contains(q.Measures, m.Name) {
					continue
				}
				if u := units[m.Name]; u != "" && u != m.Unit {
					badUnits[m.Name] = true
				}
				units[m.Name] = m.Unit
				k := key{row.Year, row.Group, m.Name}
				hits[k] = append(hits[k], Evidence{i, panel.SourceSHA256, *row.Evidence[j], m.Unit, row.Values[j]})
				s.Matched++
				s.State = "matched"
			}
		}
	}
	end, next, _ := page(q.Offset, q.Limit, q.size())
	out.Next = next
	out.Rows = []Cell{}
	n := 0
	for year := q.From; year <= q.To; year++ {
		for _, g := range q.Groups {
			for _, m := range q.Measures {
				refs := hits[key{year, g, m}]
				cell := Cell{Year: year, Group: g, Measure: m, State: "missing", Evidence: []Evidence{}}
				switch {
				case len(refs) == 0:
					out.Coverage.Missing++
				case badUnits[m] || slices.ContainsFunc(refs, func(e Evidence) bool { return !same(e.Value, refs[0].Value) }):
					cell.State = "conflict"
					out.Coverage.Conflicts++
				case refs[0].Value == nil:
					cell.State = "empty"
					cell.Unit = units[m]
					out.Coverage.Empty++
				default:
					cell.State = "observed"
					cell.Unit = units[m]
					cell.Value = refs[0].Value
					out.Coverage.Observed++
				}
				if n >= q.Offset && n < end {
					if len(refs) > 0 {
						cell.Evidence = refs
					}
					out.Rows = append(out.Rows, cell)
				}
				n++
			}
		}
	}
	if len(list) == 0 {
		out.Issues = append(out.Issues, "no_matching_series_or_measures")
	}
	for _, s := range out.Sources {
		if s.State != "matched" && !slices.Contains(out.Issues, s.State) {
			out.Issues = append(out.Issues, s.State)
		}
	}
	if len(badUnits) > 0 {
		out.Issues = append(out.Issues, "incompatible_units")
	}
	if out.Coverage.Conflicts > 0 {
		out.Issues = append(out.Issues, "review_conflicting_evidence")
	}
	if out.Coverage.Empty > 0 {
		out.Issues = append(out.Issues, "reported_empty_values")
	}
	if out.Coverage.Missing > 0 {
		out.Issues = append(out.Issues, "missing_requested_records")
	}
	out.Status = "partial"
	if out.Coverage.Observed == 0 {
		out.Status = "blocked"
	} else if out.Coverage.Requested == out.Coverage.Observed {
		out.Status = "covered"
	}
	out.summarize()
	out.Digest = seal(out)
	return out, nil
}
