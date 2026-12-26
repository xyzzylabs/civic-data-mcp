package eventsource

import "strings"

const ReferenceOnly = "reference_only"

// ReferenceSource is an editorial pointer, deliberately outside the registry
// of metadata readers. A publisher key can filter context but cannot be used
// as an archive capture ID.
type ReferenceSource struct {
	Publisher string      `json:"publisher"`
	Category  string      `json:"category"`
	Name      string      `json:"name"`
	URL       string      `json:"url"`
	Terms     string      `json:"terms_url"`
	Reviewed  string      `json:"access_date"`
	Scope     string      `json:"scope"`
	Caution   string      `json:"caution"`
	Links     []Reference `json:"links"`
}

type guide struct {
	source          ReferenceSource
	names, subjects string
	links           []entry
}

// Original navigation hints and bibliographic links only. Do not copy
// publisher records, excerpts, media URLs, thumbnails or search results.
func guides() []guide {
	return []guide{{
		source: ReferenceSource{
			Publisher: "icrc", Category: ReferenceOnly,
			Name: "International Committee of the Red Cross (ICRC) · Audiovisual Archives",
			URL:  "https://avarchives.icrc.org/", Terms: "https://avarchives.icrc.org/UsingTerms", Reviewed: "2026-12-26",
			Scope:   "Humanitarian history, armed conflict, displacement and relief. Open the public portal manually.",
			Caution: "No capture, indexing, media download or packaging. The archive prohibits database incorporation and alterations. Check item restrictions and credit. Online photos are limited to 1200 x 1200 pixels. Commercial use requires advance written authorization.",
		},
		names:    "cicr comite internacional de la cruz roja creu roja croix rouge arxiu archivo мккк красный крест красного креста архив",
		subjects: "war refugees migration humanitarian aid civil guerra refugiats refugiados migració migración conflictes ayuda ajuda humanitària humanitaria войны война беженцы миграция гуманитарная помощь",
		links: []entry{{
			Reference: Reference{
				ID: "icrc-barcelona-1938", Topic: "Barcelona 1938 · Spanish Civil War research", Period: "1938",
				URL:     "https://avarchives.icrc.org/Picture/24921",
				Credit:  "Marcel Junod, © ICRC, 1938, V-P-HIST-E-00190",
				Caution: "Year only. Do not infer a specific raid, day or aerial viewpoint. No reuse approval.",
			},
			Keywords: "bombing bombings bombardment bombardeig bombardejos bombardeo bombardeos guerra civil de españa espanyola española барселона бомбардировка бомбардировки барселоны гражданская война испания photo photograph fotografia фото",
		}},
	}}
}

// Keep broad collection terms out of item matching. Finding an archive
// about refugees does not imply that a specific photograph depicts refugees.
func (g guide) entries() []entry {
	s := g.source
	for i := range g.links {
		e := &g.links[i]
		e.Format, e.Category, e.Reuse = "link", ReferenceOnly, "context_only"
		e.Publisher, e.Terms, e.Reviewed = s.Publisher, s.Terms, s.Reviewed
		e.Caution += " " + s.Caution
		e.Keywords += " " + s.Publisher + " " + s.Name + " " + g.names
	}
	return g.links
}

// ReferenceSources matches editor-written topics and names entirely offline.
func ReferenceSources(terms []string) []ReferenceSource {
	out := []ReferenceSource{}
	for _, g := range guides() {
		s := g.source
		s.Links = []Reference{}
		match := wordsMatch(strings.Join([]string{s.Publisher, s.Name, g.names, g.subjects, s.Scope}, " "), terms)
		for _, e := range g.entries() {
			if wordsMatch(e.Topic+" "+e.Period+" "+e.Keywords, terms) {
				s.Links = append(s.Links, e.Reference)
			}
		}
		if match || len(s.Links) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// Use an explicit allowlist at both the network and replay boundaries.
func (e entry) canCapture() bool {
	if e.Category != "" {
		return false
	}
	switch e.Format {
	case "html", "report", "summary", "chronology":
		return true
	}
	return false
}

func (e entry) covers(from, until string) bool {
	// An undifferentiated year cannot substantiate a narrower time window.
	if e.Category == ReferenceOnly && len(e.Period) == 4 {
		return (from == "" || from <= e.Period+"-01-01") && (until == "" || until >= e.Period+"-12-31")
	}
	return inWindow(e.Period, from, until)
}
