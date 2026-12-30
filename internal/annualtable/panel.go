package annualtable

import (
	"cmp"
	"errors"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/payloadcheck"
)

// Selection maps four distinct source columns and orders the requested metrics.
type Selection struct {
	Year   string   `json:"year"`
	Group  string   `json:"group"`
	Metric string   `json:"metric"`
	Value  string   `json:"value"`
	Select []string `json:"select"`
}

// Panel binds every observed count and empty cell to one exact CSV.
// Ignored lists ordinals of unselected metrics in source order.
type Panel struct {
	SourceSHA256 string `json:"source_sha256"`
	Rows         []Row  `json:"rows"`
	Ignored      []int  `json:"ignored"`
}

// Row arrays follow Selection.Select. Only an absent metric has ordinal zero
// and nil evidence. A reported empty cell has a nil value and real evidence.
type Row struct {
	Year     int        `json:"year"`
	Group    string     `json:"group"`
	Values   []*int     `json:"values"`
	Records  []int      `json:"records"`
	Evidence []*Locator `json:"evidence"`
}

// Project validates a long table and sorts observed pairs by year and group.
// Bound column names at the transport layer when repeating locators in JSON.
func Project(csvText string, q Selection) (Panel, error) {
	return project(csvText, q, dialect{separator: ','})
}

// ProjectValidated uses the dialect of a CSV already checked by
// payloadcheck.Check. Keep any BOM in the source digest and byte offsets.
func ProjectValidated(csvText string, q Selection) (Panel, error) {
	if len(csvText) > MaxBytes {
		return Panel{}, errors.New("annual CSV exceeds byte limit")
	}
	sep, start, reason := payloadcheck.CSVLayout([]byte(csvText))
	if reason != "" {
		return Panel{}, errors.New("invalid annual CSV dialect")
	}
	format := dialect{separator: sep, headerStart: int64(start)}
	if q.Metric == "" && q.Value == "" {
		return widePanel(csvText, q, format)
	}
	return project(csvText, q, format)
}

func project(csvText string, q Selection, format dialect) (Panel, error) {
	if len(q.Select) == 0 || len(q.Select) > MaxMetrics {
		return Panel{}, errors.New("invalid metric selection size")
	}
	selected := make(map[string]int, len(q.Select))
	for i, name := range q.Select {
		if _, exists := selected[name]; exists || !validName(name) {
			return Panel{}, errors.New("invalid or duplicate metric selection")
		}
		selected[name] = i
	}
	type cell struct {
		pair
		metric string
	}
	seen := map[cell]bool{}
	index := map[pair]int{}
	out := Panel{Ignored: []int{}}
	err := scan(csvText, format, []string{q.Year, q.Group, q.Metric, q.Value}, func(r record) error {
		metric := r.extra[0]
		id := cell{r.pair, metric}
		if !validName(metric) || seen[id] {
			return errors.New("invalid or repeated annual metric")
		}
		seen[id] = true

		// Keep the observed pair even when every metric is unselected.
		i, exists := index[r.pair]
		if !exists {
			i = len(out.Rows)
			index[r.pair] = i
			out.Rows = append(out.Rows, Row{
				Year: r.year, Group: r.group,
				Values: make([]*int, len(selected)), Records: make([]int, len(selected)),
				Evidence: make([]*Locator, len(selected)),
			})
		}
		j, wanted := selected[metric]
		if !wanted {
			out.Ignored = append(out.Ignored, r.ordinal)
			return nil
		}
		count, err := parseCount(r.extra[1])
		if err != nil {
			return err
		}
		loc := r.locate(q.Value)
		out.Rows[i].Values[j] = count
		out.Rows[i].Records[j] = r.ordinal
		out.Rows[i].Evidence[j] = &loc
		return nil
	})
	if err != nil {
		return Panel{}, err
	}
	slices.SortFunc(out.Rows, func(a, b Row) int {
		if a.Year != b.Year {
			return cmp.Compare(a.Year, b.Year)
		}
		return cmp.Compare(a.Group, b.Group)
	})
	out.SourceSHA256 = digest(csvText)
	return out, nil
}
