// Command usage-terms records explicit decisions for a single proposed paid project.
package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"unicode/utf8"
)

const maxInput = 256 << 10

var validID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,47}$")

type source struct {
	ID     string   `json:"id"`
	Allow  []string `json:"allow"`
	Deny   []string `json:"deny"`
	Credit bool     `json:"credit"`
}

type result struct {
	Schema  string   `json:"schema"`
	Sources []source `json:"sources"`
}

type reader struct{ *json.Decoder }

func (d reader) take(want any) bool {
	t, err := d.Token()
	return err == nil && t == want
}

// Match decoded keys exactly and consume each required member once.
func (d reader) object(required map[string]func() bool) bool {
	if !d.take(json.Delim('{')) {
		return false
	}
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || required[key] == nil || !required[key]() {
			return false
		}
		delete(required, key)
	}
	return d.take(json.Delim('}')) && len(required) == 0
}

func (d reader) actions(dst *[]string, seen map[string]bool) bool {
	if !d.take(json.Delim('[')) {
		return false
	}
	*dst = []string{}
	for d.More() {
		t, err := d.Token()
		name, ok := t.(string)
		if err != nil || !ok || seen[name] {
			return false
		}
		switch name {
		case "acquire", "retain", "analyze", "send_model", "deliver_aggregate", "redistribute":
			seen[name] = true
			*dst = append(*dst, name)
		default:
			return false
		}
	}
	slices.Sort(*dst)
	return d.take(json.Delim(']'))
}

func (d reader) source(s *source) bool {
	// Both lists share this set so a repeated or contradictory decision fails.
	seen := map[string]bool{}
	return d.object(map[string]func() bool{
		"id": func() bool {
			t, err := d.Token()
			id, ok := t.(string)
			s.ID = id
			return err == nil && ok && validID.MatchString(id)
		},
		"kind":  func() bool { return d.take("dataset") },
		"allow": func() bool { return d.actions(&s.Allow, seen) },
		"deny":  func() bool { return d.actions(&s.Deny, seen) },
		"credit": func() bool {
			t, err := d.Token()
			credit, ok := t.(bool)
			s.Credit = credit
			return err == nil && ok
		},
	})
}

func parse(raw []byte) (result, bool) {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return result{}, false
	}
	d := reader{json.NewDecoder(bytes.NewReader(raw))}
	out := result{Schema: "use_inputs/v1"}
	ids := map[string]bool{}
	ok := d.object(map[string]func() bool{
		"schema": func() bool { return d.take("use_terms/v1") },
		"sources": func() bool {
			if !d.take(json.Delim('[')) {
				return false
			}
			for d.More() {
				var s source
				if len(out.Sources) == 64 || !d.source(&s) || ids[s.ID] {
					return false
				}
				ids[s.ID] = true
				out.Sources = append(out.Sources, s)
			}
			return d.take(json.Delim(']')) && len(out.Sources) > 0
		},
	})
	if !ok {
		return result{}, false
	}
	slices.SortFunc(out.Sources, func(a, b source) int { return cmp.Compare(a.ID, b.ID) })
	return out, true
}

func run(args []string, in io.Reader, out, stderr io.Writer) int {
	if len(args) == 0 {
		raw, err := io.ReadAll(io.LimitReader(in, maxInput+1))
		if err == nil && len(raw) <= maxInput {
			if v, ok := parse(raw); ok && json.NewEncoder(out).Encode(v) == nil {
				return 0
			}
		}
	}
	fmt.Fprintln(stderr, "invalid usage terms")
	return 1
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
