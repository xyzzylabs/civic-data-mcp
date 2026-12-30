package main

import "github.com/xyzzylabs/civic-data-mcp/internal/annualtable"

type result struct {
	Schema  string `json:"schema"`
	Rows    []row  `json:"rows"`
	Ignored []int  `json:"ignored"`
}

type row struct {
	Year    int    `json:"year"`
	Group   string `json:"group"`
	Values  []*int `json:"values"`
	Records []int  `json:"records"`
}

// Keep the compact v1 shape. The shared projector also supplies byte evidence.
func project(q query) (result, bool) {
	panel, err := annualtable.Project(q.csv, q.selection)
	if err != nil {
		return result{}, false
	}
	out := result{Schema: "annual_panel_result/v1", Rows: make([]row, len(panel.Rows)), Ignored: panel.Ignored}
	for i, r := range panel.Rows {
		out.Rows[i] = row{r.Year, r.Group, r.Values, r.Records}
	}
	return out, true
}
