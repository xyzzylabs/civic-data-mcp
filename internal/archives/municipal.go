package archives

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"golang.org/x/net/html"
)

// AMB curates exhibitions on its own website. These are exhibition and
// caption records, distinct from the separate municipal catalogue's holdings.
const (
	municipalProtocol  = "AMB public exhibitions"
	municipalOrigin    = "https://ajuntament.barcelona.cat"
	municipalPrefix    = "/arxiumunicipal/ca/"
	municipalGroup     = "exposicions-virtuals"
	municipalIndex     = municipalPrefix + "activitats-i-difusio/" + municipalGroup
	municipalFeatured  = "setmana-tragica"
	municipalPublisher = "Arxiu Municipal de Barcelona"
)

var (
	municipalSlug      = regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$")
	municipalMediaPath = regexp.MustCompile("^/arxiumunicipal/sites/default/files/[0-9]{4}-[0-9]{2}/[0-9A-Za-z_%()-]+[.]jpg$")
)

// Identifiers are publisher path segments. Only the reviewed exhibition
// sections accept caption extraction. Never request media links.
func municipalPath(id string) string {
	switch id {
	case municipalGroup:
		return municipalIndex
	case "1979-1984-la-barcelona-dels-10-districtes":
		return municipalPrefix + id
	case municipalFeatured + ":la-barcelona-de-principis-del-segle-xx-0",
		municipalFeatured + ":el-fets-de-juliol-la-ciutat-en-flames-0",
		municipalFeatured + ":la-repressio-i-la-represa-de-la-liturgia":
		return municipalIndex + "/" + strings.Replace(id, ":", "/", 1)
	}
	if len(id) > 120 || !municipalSlug.MatchString(id) {
		return ""
	}
	return municipalIndex + "/" + id
}

func municipalAddress(a Archive, q Request, token string) (string, error) {
	req := Request{Archive: "amb", Action: q.Action, Set: q.Set, Identifier: q.Identifier, DryRun: q.DryRun}
	invalidQuery := invalid("use AMB sets, records with an exhibition set, or record with a slug or caption identifier")
	if a.ID != "amb" || a.Endpoint != municipalOrigin+municipalIndex || q != req || token != "" {
		return "", invalidQuery
	}
	id := municipalGroup
	switch q.Action {
	case "sets":
		if q.Set != "" || q.Identifier != "" {
			return "", invalidQuery
		}
	case "records":
		if q.Identifier != "" || q.Set != "" && q.Set != municipalGroup && q.Set != municipalFeatured && !strings.HasPrefix(q.Set, municipalFeatured+":") {
			return "", invalidQuery
		}
		if q.Set != "" {
			id = q.Set
		}
	case "record":
		if q.Set != "" || q.Identifier == "" || q.Identifier == municipalGroup {
			return "", invalidQuery
		}
		id = q.Identifier
		if section, hash, caption := strings.Cut(id, ":caption:"); caption {
			if !strings.HasPrefix(section, municipalFeatured+":") || !snapshot.DigestPattern.MatchString(hash) {
				return "", invalidQuery
			}
			id = section
		}
	default:
		return "", invalidQuery
	}
	if p := municipalPath(id); p != "" {
		return municipalOrigin + p, nil
	}
	return "", invalidQuery
}

func (d *decoded) municipal(a Archive, x stored) error {
	q := x.Request
	raw, err := municipalAddress(a, q, x.Token)
	if err != nil || d.rec.URL != raw || !utf8.Valid(x.Data) {
		return bad()
	}
	// Looking up one caption reads its parent page, checks all keys and
	// returns only an exact match. The local digest never leaves the host.
	var selected string
	if section, _, ok := strings.Cut(q.Identifier, ":caption:"); ok {
		selected = q.Identifier
		q = Request{Archive: q.Archive, Action: "records", Set: section}
	}
	doc, err := html.Parse(bytes.NewReader(x.Data))
	if err != nil {
		return bad()
	}
	tags := map[string]string{}
	var anchors, slides []*html.Node
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		var key, val string
		switch n.Data {
		case "link":
			if htmlAttr(n, "rel") == "canonical" {
				key, val = "canonical", htmlAttr(n, "href")
			}
		case "meta":
			key, val = htmlAttr(n, "property"), htmlAttr(n, "content")
		case "a":
			anchors = append(anchors, n)
		case "div":
			if htmlClass(n, "multimedia-carousel") {
				for child := range n.ChildNodes() {
					if child.Type == html.ElementNode && htmlClass(child, "item") {
						slides = append(slides, child)
					}
				}
			}
		}
		switch key {
		case "canonical", "og:title", "og:url", "og:site_name", "og:updated_time":
			if _, present := tags[key]; present {
				return bad()
			}
			tags[key] = val
		}
	}
	if tags["canonical"] != raw || tags["og:url"] != raw || tags["og:site_name"] != municipalPublisher || strings.TrimSpace(tags["og:title"]) == "" {
		return bad()
	}
	modified, err := time.Parse(time.RFC3339, tags["og:updated_time"])
	if err != nil {
		return bad()
	}
	// Preserve the publisher page update time separately. A year occurring
	// in a title is not a verified photograph date or an event timestamp.
	seen := map[string]bool{}
	add := func(id, title, typ, path string, sets ...string) bool {
		if id == "" || seen[id] || len(d.items) >= 250 || path == "" {
			return false
		}
		seen[id] = true
		item := Item{ID: id, Link: municipalOrigin + path, Sets: sets, Titles: []string{title}, Types: []string{typ}, Publishers: []string{municipalPublisher}, Languages: []string{"ca"}}
		if q.Action == "record" {
			item.Updated = modified.UTC().Format(time.RFC3339)
		}
		item.clean()
		if len(item.Titles) != 1 {
			return false
		}
		d.items = append(d.items, item)
		return true
	}
	switch {
	case q.Action == "record":
		typ, group := "Virtual exhibition", municipalGroup
		if strings.Contains(q.Identifier, ":") {
			typ, group = "Exhibition section", municipalFeatured
		}
		if !add(q.Identifier, tags["og:title"], typ, municipalPath(q.Identifier), group) {
			return bad()
		}
	case q.Set == "" || q.Set == municipalGroup:
		if tags["og:title"] != "Exposicions Virtuals" {
			return bad()
		}
		if q.Action == "sets" {
			if !add(municipalGroup, tags["og:title"], "Exhibition index", municipalIndex) {
				return bad()
			}
		}
		for _, n := range anchors {
			if n.Parent == nil || n.Parent.Data != "strong" || !htmlClass(n.Parent, "strongTitle") {
				continue
			}
			path := htmlAttr(n, "href")
			id := path[strings.LastIndex(path, "/")+1:]
			if path == "" || path != municipalPath(id) || id == municipalGroup {
				continue
			}
			if q.Action == "sets" && id != municipalFeatured {
				continue
			}
			if !add(id, htmlText(n), "Virtual exhibition", path, municipalGroup) {
				return bad()
			}
		}
	case q.Set == municipalFeatured:
		for _, n := range anchors {
			if !htmlClass(n, "dropdown-item") {
				continue
			}
			path := htmlAttr(n, "href")
			id := municipalFeatured + ":" + path[strings.LastIndex(path, "/")+1:]
			if path == "" || path != municipalPath(id) {
				continue
			}
			if !add(id, htmlText(n), "Exhibition section", path, municipalFeatured) {
				return bad()
			}
		}
	default:
		for _, n := range slides {
			var title, media string
			for el := range n.Descendants() {
				if el.Type != html.ElementNode {
					continue
				}
				if el.Data == "h2" && htmlClass(el, "titleSection") {
					if title != "" {
						return bad()
					}
					title = htmlText(el)
				}
				if el.Data == "a" && htmlClass(el, "galery-main-class") {
					if media != "" {
						return bad()
					}
					media = htmlAttr(el, "href")
				}
			}
			if !municipalMediaPath.MatchString(media) {
				return bad()
			}
			// A local, section-scoped key for a caption, never a catalogue accession.
			id := q.Set + ":caption:" + snapshot.Hash([]byte(media))
			if !add(id, title, "Exhibition caption", municipalPath(q.Set), municipalFeatured, q.Set) {
				return bad()
			}
		}
	}
	if len(d.items) == 0 {
		return bad()
	}
	if selected != "" {
		pos := slices.IndexFunc(d.items, func(i Item) bool { return i.ID == selected })
		if pos < 0 {
			return fail("not_found", "unknown AMB caption in the current exhibition page")
		}
		d.items = []Item{d.items[pos]}
	}
	return nil
}
