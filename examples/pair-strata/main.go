// Command pair-strata groups a single request by ordered keys and fixed-width bins.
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

const (
	maxInput   = 256 << 10
	maxColumns = 6
	maxRows    = 512
	maxNumber  = 1_000_000_000
)

var invalid = errors.New("invalid strata request")

type row struct {
	id     string
	keys   []string
	values []int
}

type request struct {
	rows   []row
	widths []int
}

type assignment struct {
	ID    string `json:"id"`
	Group string `json:"group"`
}

type result struct {
	Schema string       `json:"schema"`
	Rows   []assignment `json:"rows"`
}

func group(q request) result {
	// All rows have the same dimensions. Array comparison preserves field
	// boundaries and order, including repeated keys and zero-valued bins.
	type tuple struct {
		keys [maxColumns]string
		bins [maxColumns]int
	}
	slices.SortFunc(q.rows, func(a, b row) int { return cmp.Compare(a.id, b.id) })
	first := make(map[tuple]string)
	out := result{Schema: "strata_result/v1", Rows: make([]assignment, 0, len(q.rows))}
	for _, r := range q.rows {
		var key tuple
		copy(key.keys[:], r.keys)
		for i, v := range r.values {
			key.bins[i] = v / q.widths[i]
		}
		if _, ok := first[key]; !ok {
			first[key] = r.id
		}
		out.Rows = append(out.Rows, assignment{ID: r.id, Group: first[key]})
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
	return json.NewEncoder(out).Encode(group(q))
}

func main() {
	if run(os.Args[1:], os.Stdin, os.Stdout) != nil {
		fmt.Fprintln(os.Stderr, invalid)
		os.Exit(1)
	}
}
