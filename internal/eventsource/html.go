package eventsource

import (
	"bytes"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"golang.org/x/net/html"
)

func attr(n *html.Node, k string) string {
	for _, a := range n.Attr {
		if a.Key == k && a.Namespace == "" {
			return a.Val
		}
	}
	return ""
}
func text(n *html.Node) string {
	var s strings.Builder
	for v := range n.Descendants() {
		if v.Type == html.TextNode && v.Parent.Data != "script" && v.Parent.Data != "style" {
			s.WriteString(v.Data)
			s.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(s.String()), " ")
}
func clip(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if x := []rune(s); len(x) > max {
		return string(x[:max]) + "…"
	}
	return s
}
func has(n *html.Node, c string) bool { return slices.Contains(strings.Fields(attr(n, "class")), c) }

var (
	anchor = regexp.MustCompile("^event-[0-9]+$")
	day    = regexp.MustCompile(`\b[0-9]{2}/[0-9]{2}/[0-9]{4}\b`)
	count  = regexp.MustCompile(`(?i)([1-9]\.[0-9]{3}\.[0-9]{3}) (?:personas|persones|habitantes|habitants|residentes|residents|empadronad[oa]s|inscritas)\b`)
)

func chronology(root *html.Node) []Event {
	var out []Event
	for g := range root.Descendants() {
		if !has(g, "event-group") {
			continue
		}
		year := ""
		for n := range g.Descendants() {
			if has(n, "event-year") {
				year = text(n)
				continue
			}
			if !has(n, "event-item") || !anchor.MatchString(attr(n, "id")) {
				continue
			}
			if _, err := time.Parse("2006", year); err != nil {
				continue
			}
			e := Event{Date: year, Anchor: attr(n, "id")}
			for part := range n.Descendants() {
				if has(part, "event-date") {
					if d, err := time.Parse("January 2 2006", strings.TrimSuffix(text(part), ".")+" "+year); err == nil {
						e.Date = d.Format(time.DateOnly)
					}
				}
				if has(part, "event-description") {
					e.Text = clip(text(part), 300)
				}
			}
			if e.Text != "" {
				out = append(out, e)
			}
			if len(out) > 1000 {
				return nil
			}
		}
	}
	return out
}
func parse(e entry, b []byte) (Metadata, error) {
	bad := fail("unexpected_document", "publisher title or required evidence missing")
	var m Metadata
	doc, err := html.Parse(bytes.NewReader(b))
	if err != nil {
		return m, bad
	}
	var official, summary, body string
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		switch n.Data {
		case "title":
			if m.Title == "" {
				m.Title = clip(text(n), 320)
			}
		case "meta":
			c := attr(n, "content")
			switch attr(n, "property") {
			case "og:title":
				official = clip(c, 320)
			case "og:description":
				summary = clip(c, 360)
			case "article:published_time":
				if _, err := time.Parse(time.RFC3339, c); err == nil {
					m.Published = c
				}
			}
			if attr(n, "name") == "description" {
				m.Description = clip(c, 360)
			}
		case "body":
			body = text(n)
		}
	}
	if m.Title == "" {
		m.Title = official
	}
	if m.Description == "" {
		m.Description = summary
	}
	if m.Title == "" || len(body) < 16 || e.Marker == "" || !strings.Contains(catalog.Normalize(m.Title+" "+official+" "+m.Description+" "+body), e.Marker) {
		return Metadata{}, bad
	}
	if e.Format == "chronology" {
		m.Events = chronology(doc)
		if len(m.Events) == 0 {
			return Metadata{}, bad
		}
	}
	if e.Format == "summary" || e.Format == "report" || e.ID == "padro-news" {
		if d, err := time.Parse("02/01/2006", day.FindString(m.Title)); err == nil {
			m.AsOf = d.Format(time.DateOnly)
		} else if e.ID != "padro-news" {
			return Metadata{}, bad
		}
		if e.ID == "padro-news" {
			// Pin the reviewed edition independently of the article publication date.
			if !strings.Contains(catalog.Normalize(body), "1 de enero de 2026") && !strings.Contains(catalog.Normalize(body), "la ciudad en el 2026 tiene") {
				return m, nil
			}
			m.AsOf = "2026-01-01"
		}
		if e.Format == "report" || e.ID == "padro-news" {
			for _, s := range count.FindAllStringSubmatch(body, -1) {
				v, _ := strconv.Atoi(strings.ReplaceAll(s[1], ".", ""))
				if m.Residents != 0 && v != m.Residents {
					m.Residents = 0
					break
				}
				m.Residents = v
			}
		}
	}
	return m, nil
}
