// Command measurement-coverage checks the declared coverage of local records.
package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
)

const maxInput = 256 << 10

var invalid = errors.New("invalid coverage query")

type dimensions struct {
	scope, grain, unit string
	start, end         int64
}

type record struct {
	dimensions
	id, measure, access string
}

type query struct {
	dimensions
	needs   []string
	records []record
}

type hit struct {
	ID   string   `json:"id"`
	Gaps []string `json:"gaps"`
}

type item struct {
	Measure string `json:"measure"`
	Hits    []hit  `json:"hits"`
}

type result struct {
	Schema string `json:"schema"`
	Items  []item `json:"items"`
}

func gaps(want dimensions, r record) []string {
	out := []string{}
	if r.access == "metadata" {
		out = append(out, "access")
	}
	if r.scope != want.scope {
		out = append(out, "scope")
	}
	if r.grain != want.grain {
		out = append(out, "grain")
	}
	if r.unit != want.unit {
		out = append(out, "unit")
	}
	if r.start > want.start || r.end < want.end {
		out = append(out, "period")
	}
	return out
}

func coverage(q query) result {
	out := result{Schema: "measurement_coverage/v1"}
	for _, need := range slices.Sorted(slices.Values(q.needs)) {
		group := item{Measure: need, Hits: []hit{}}
		for _, r := range q.records {
			if r.access == "denied" || r.measure != need {
				continue
			}
			group.Hits = append(group.Hits, hit{ID: r.id, Gaps: gaps(q.dimensions, r)})
		}
		slices.SortFunc(group.Hits, func(a, b hit) int { return cmp.Compare(a.ID, b.ID) })
		out.Items = append(out.Items, group)
	}
	return out
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) != 0 {
		return invalid
	}
	raw, err := io.ReadAll(io.LimitReader(in, maxInput+1))
	if err != nil || len(raw) > maxInput {
		return invalid
	}
	q, err := parse(raw)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(coverage(q))
}

func main() {
	if run(os.Args[1:], os.Stdin, os.Stdout) != nil {
		fmt.Fprintln(os.Stderr, invalid)
		os.Exit(1)
	}
}
