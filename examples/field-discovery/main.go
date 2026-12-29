// Command field-discovery matches caller-supplied field names to concept aliases.
package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

const maxInput = 256 << 10

var invalid = errors.New("invalid field query")

type entry struct {
	id    string
	names []string
}

type query struct {
	concepts, layers []entry
}

type item struct {
	ID      string   `json:"id"`
	Matched []string `json:"matched"`
}

type result struct {
	Schema string `json:"schema"`
	Items  []item `json:"items"`
}

func normalize(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), "_", "")
}

func discover(q query) (result, error) {
	aliases := map[string]string{}
	for _, concept := range q.concepts {
		if len(concept.names) == 0 {
			return result{}, invalid
		}
		for _, name := range concept.names {
			key := normalize(name)
			if _, exists := aliases[key]; exists {
				return result{}, invalid
			}
			aliases[key] = concept.id
		}
	}

	out := result{Schema: "field_hits/v1", Items: make([]item, 0, len(q.layers))}
	for _, layer := range q.layers {
		matched := []string{}
		seen := map[string]bool{}
		for _, name := range layer.names {
			id, ok := aliases[normalize(name)]
			if ok && !seen[id] {
				seen[id] = true
				matched = append(matched, id)
			}
		}
		slices.Sort(matched)
		out.Items = append(out.Items, item{ID: layer.id, Matched: matched})
	}
	slices.SortFunc(out.Items, func(a, b item) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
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
	observed, err := discover(q)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(observed)
}

func main() {
	if run(os.Args[1:], os.Stdin, os.Stdout) != nil {
		fmt.Fprintln(os.Stderr, invalid)
		os.Exit(1)
	}
}
