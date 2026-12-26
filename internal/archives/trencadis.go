package archives

import (
	"bytes"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const trencadisKind = "Diaris i revistes"

var trencadisID = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
var trencadisSet = regexp.MustCompile(`^/dem/catalog/as_fronts/collection\?id=([1-9][0-9]{0,9})&locale=ca$`)
var trencadisDate = regexp.MustCompile(`^(?:[0-9]{1,2} [\p{L}]+ )?[0-9]{4}(?:-[0-9]{4})?$`)

func trencadisAddress(a Archive, q Request, token string) (string, error) {
	if q.From == "" && q.Until == "" && q.Query == "" {
		switch q.Action {
		case "sets":
			if q.Identifier == "" && q.Set == "" && token == "" {
				return a.Endpoint + "as_fronts/collection?id=15&locale=ca", nil
			}
		case "record":
			if trencadisID.MatchString(q.Identifier) && q.Set == "" && token == "" {
				return a.Endpoint + "details/" + q.Identifier + "?locale=ca", nil
			}
		case "records":
			if trencadisID.MatchString(q.Set) && q.Identifier == "" {
				if _, err := pageNumber(token); err != nil {
					return "", err
				}
				v := url.Values{"dem_discovery_search[collection_id]": {q.Set}}
				if token != "" {
					v.Set("page", token)
				}
				return a.Endpoint + "searches?" + v.Encode(), nil
			}
		}
	}
	return "", invalid("use Trencadís sets, records with a numeric press collection or record with a numeric title ID")
}

// Only label a catalog page as press when the entire document-type
// facet has exactly one value. A mixed collection can also mention press.
func pressFacet(n *html.Node) bool {
	if n.Data != "ul" || !htmlClass(n, "facet-ul") || htmlAttr(n, "data-total") != "1" || n.Parent == nil {
		return false
	}
	heading := false
	for a := range n.Parent.ChildNodes() {
		if a.Data == "a" && htmlAttr(a, "data-target") == "#"+htmlAttr(n, "id") && htmlText(a) == "Tipus de document" {
			heading = true
		}
	}
	labels := 0
	for span := range n.Descendants() {
		if span.Data == "span" && htmlClass(span, "facet_filter_name") {
			labels++
			if htmlText(span) != trencadisKind {
				return false
			}
		}
	}
	return heading && labels == 1
}

// Newspaper listings describe titles and date ranges. Never infer issue
// dates from the first or last year and never fetch the linked scans.
func (d *decoded) trencadis(a Archive, x stored) error {
	q := x.Request
	doc, err := html.Parse(bytes.NewReader(x.Data))
	if err != nil || !utf8.Valid(x.Data) {
		return bad()
	}
	if q.Action == "record" {
		return d.trencadisDetail(doc, q.Identifier)
	}
	page, err := pageNumber(x.Token)
	if err != nil {
		return err
	}
	var heading, collection, current, next bool
	seen := map[string]bool{}
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		id := htmlAttr(n, "id")
		if n.Data == "h2" && htmlText(n) == trencadisKind && q.Action == "sets" || q.Action == "records" && pressFacet(n) {
			heading = true
		}
		if n.Data == "input" && id == "dem_discovery_search_collection_id" && htmlAttr(n, "value") == q.Set {
			collection = true
		}
		if htmlAttr(n, "aria-current") == "page" {
			if htmlText(n) != strconv.Itoa(page) {
				return bad()
			}
			current = true
		}
		if n.Data != "a" {
			continue
		}
		href := htmlAttr(n, "href")
		var item Item
		if q.Action == "sets" {
			sub := trencadisSet.FindStringSubmatch(href)
			if sub == nil {
				continue
			}
			item = Item{ID: sub[1], Titles: []string{htmlAttr(n, "aria-label")}, Link: "https://trencadis.diba.cat" + href}
		} else {
			if htmlAttr(n, "rel") == "next" {
				u, err := url.Parse(href)
				if err != nil || u.Host != "" || u.Scheme != "" || u.Path != "/ca/dem/catalog/searches" || u.Query().Get("page") != strconv.Itoa(page+1) || u.Query().Get("dem_discovery_search[collection_id]") != q.Set {
					return bad()
				}
				next = true
			}
			if !strings.HasPrefix(id, "item-") {
				continue
			}
			num := strings.TrimPrefix(id, "item-")
			if !trencadisID.MatchString(num) || href != "/dem/catalog/details/"+num+"?collection_id="+q.Set+"&locale=ca" || n.Parent == nil || n.Parent.Data != "h3" || n.Parent.Parent == nil || !htmlClass(n.Parent.Parent, "content") {
				return bad()
			}
			item = Item{ID: num, Link: a.Endpoint + "details/" + num + "?locale=ca", Sets: []string{q.Set}, Titles: []string{htmlText(n)}, Types: []string{trencadisKind}}
			for p := range n.Parent.Parent.Descendants() {
				if p.Data != "p" || p.Parent == nil || htmlAttr(p.Parent, "data-emerald-hook") != "discovery_item_details" {
					continue
				}
				v := htmlText(p)
				switch {
				case strings.HasPrefix(v, "per "):
					item.Creators = append(item.Creators, strings.TrimPrefix(v, "per "))
				case trencadisDate.MatchString(v):
					item.Dates = append(item.Dates, v)
				case strings.Contains(v, ", "):
					item.Coverage = append(item.Coverage, v)
				}
			}
		}
		item.clean()
		if len(item.Titles) == 0 || seen[item.ID] || len(d.items) >= 500 {
			return bad()
		}
		seen[item.ID] = true
		d.items = append(d.items, item)
	}
	if !heading || len(d.items) == 0 || q.Action == "records" && (!collection || (next || page > 1) && !current) {
		return bad()
	}
	if next && page < 500 {
		d.token = strconv.Itoa(page + 1)
	}
	return nil
}
func (d *decoded) trencadisDetail(doc *html.Node, id string) error {
	i := Item{ID: id, Link: d.rec.URL}
	bound := false
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if n.Data == "a" && htmlAttr(n, "id") == "document-list-btn" && strings.HasPrefix(htmlAttr(n, "href"), "/dem/catalog/details/diba"+id+"/document_list?") {
			bound = true
		}
		if n.Data != "dl" || !htmlClass(n, "single-metadata--field") {
			continue
		}
		var field string
		for c := range n.ChildNodes() {
			if c.Data == "dt" {
				field = htmlText(c)
			}
			if c.Data != "dd" {
				continue
			}
			v := strings.Split(htmlText(c), "|")
			switch field {
			case "Títol":
				i.Titles = append(i.Titles, v...)
			case "Tema":
				i.Subjects = append(i.Subjects, v...)
			case "Editor":
				i.Publishers = append(i.Publishers, v...)
			case "Autor":
				i.Creators = append(i.Creators, v...)
			case "Data":
				i.Dates = append(i.Dates, v...)
			case "Llengua":
				i.Languages = append(i.Languages, v...)
			case "Municipi o comarca":
				i.Coverage = append(i.Coverage, v...)
			case "Tipus de document":
				i.Types = append(i.Types, v...)
			case "Drets":
				i.Rights = append(i.Rights, v...)
			}
		}
	}
	i.clean()
	if !bound || len(i.Titles) == 0 || !slices.Contains(i.Types, trencadisKind) {
		return bad()
	}
	d.items = []Item{i}
	return nil
}
