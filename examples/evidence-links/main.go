// Command evidence-links searches one authorized in-memory projection.
package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const maxInput = 256 << 10

var (
	idPattern      = regexp.MustCompile("^[a-z][a-z0-9_-]{0,47}$")
	locatorPattern = regexp.MustCompile("^[a-z][a-z0-9_/-]{0,95}$")
	invalid        = errors.New("invalid link query")
)

type record struct {
	id, family, title, text, locator, access string
	requires                                 []string
}

type query struct {
	terms   []string
	records []record
}

type hit struct {
	ID        string   `json:"id"`
	Family    string   `json:"family"`
	Locator   string   `json:"locator"`
	Access    string   `json:"access"`
	MatchedIn string   `json:"matched_in"`
	Requires  []string `json:"requires"`
}

type page struct {
	Schema   string `json:"schema"`
	Provider string `json:"provider"`
	Hits     []hit  `json:"hits"`
}

func validText(s string) bool {
	return len(s) <= 8192 && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (r record) valid() bool {
	if !idPattern.MatchString(r.id) || !idPattern.MatchString(r.family) ||
		!locatorPattern.MatchString(r.locator) || !validText(r.title) || !validText(r.text) {
		return false
	}
	for _, target := range r.requires {
		if target == r.id || !idPattern.MatchString(target) {
			return false
		}
	}
	return r.access == "fragment" || ((r.access == "metadata" || r.access == "denied") && r.text == "")
}

func search(q query) page {
	matches := func(value string) bool {
		value = strings.ToLower(value)
		for _, term := range q.terms {
			if strings.Contains(value, term) {
				return true
			}
		}
		return false
	}

	out := page{Schema: "evidence_links/v1", Provider: "data", Hits: []hit{}}
	for _, r := range q.records {
		if r.access == "denied" {
			continue
		}
		var field string
		switch {
		case matches(r.title):
			field = "title"
		case r.access == "fragment" && matches(r.text):
			field = "text"
		default:
			continue
		}
		links := []string{}
		if r.access == "fragment" {
			// Keep supplied IDs even when their records are outside this collection.
			links = append(links, r.requires...)
			slices.Sort(links)
		}
		out.Hits = append(out.Hits, hit{r.id, r.family, r.locator, r.access, field, links})
	}
	slices.SortFunc(out.Hits, func(a, b hit) int { return cmp.Compare(a.ID, b.ID) })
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
	return json.NewEncoder(out).Encode(search(q))
}

func main() {
	if run(os.Args[1:], os.Stdin, os.Stdout) != nil {
		fmt.Fprintln(os.Stderr, invalid)
		os.Exit(1)
	}
}
