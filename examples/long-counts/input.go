package main

import "github.com/xyzzylabs/civic-data-mcp/internal/strictinput"

type label struct{ raw, group string }

type query struct {
	csv, group, indicator, value string
	numerator, denominator       string
	ignore                       []string
	labels                       []label
}

func parse(raw []byte) (query, bool) {
	d, ok := strictinput.NewJSON(raw)
	if !ok {
		return query{}, false
	}

	var q query
	var schema string
	ok = d.Object(strictinput.Fields{
		"schema":      d.Text(&schema),
		"csv":         d.Text(&q.csv),
		"group":       d.Text(&q.group),
		"indicator":   d.Text(&q.indicator),
		"value":       d.Text(&q.value),
		"numerator":   d.Text(&q.numerator),
		"denominator": d.Text(&q.denominator),
		"ignore": d.Array(32, func() bool {
			var name string
			if !d.Text(&name)() {
				return false
			}
			q.ignore = append(q.ignore, name)
			return true
		}),
		"labels": d.Array(128, func() bool {
			var l label
			if !d.Object(strictinput.Fields{"raw": d.Text(&l.raw), "group": d.Text(&l.group)}) {
				return false
			}
			q.labels = append(q.labels, l)
			return true
		}),
	})
	return q, ok && schema == "long_counts/v1" && len(q.csv) <= 256<<10 && len(q.labels) > 0
}
