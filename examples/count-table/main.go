// Command count-table projects validated CSV counts into ordered JSON rows.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/xyzzylabs/civic-data-mcp/internal/strictinput"
)

const maxInput = 1 << 20

type query struct {
	csv, group, numerator, denominator string
	filterColumn, filterValue          string
}

type result struct {
	Schema string `json:"schema"`
	Rows   []row  `json:"rows"`
}

func readQuery(in io.Reader) (query, bool) {
	raw, err := io.ReadAll(io.LimitReader(in, maxInput+1))
	if err != nil || len(raw) > maxInput {
		return query{}, false
	}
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
		"numerator":   d.Text(&q.numerator),
		"denominator": d.Text(&q.denominator),
		"filter": func() bool {
			return d.Object(strictinput.Fields{"column": d.Text(&q.filterColumn), "value": d.Text(&q.filterValue)})
		},
	})
	return q, ok && schema == "count_table/v1"
}

func run(args []string, in io.Reader, out, stderr io.Writer) int {
	if len(args) == 0 {
		if q, ok := readQuery(in); ok {
			rows, valid := project(q)
			if valid && json.NewEncoder(out).Encode(result{"count_rows/v1", rows}) == nil {
				return 0
			}
		}
	}
	fmt.Fprintln(stderr, "invalid count table")
	return 1
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
