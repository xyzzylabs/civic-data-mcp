package archives

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"golang.org/x/net/html"
)

// Keep only descriptive fields. Dublin Core can repeat every field. In
// particular, repository accession timestamps often precede the work year.
type dc struct {
	Titles     []string `xml:"http://purl.org/dc/elements/1.1/ title"`
	Creators   []string `xml:"http://purl.org/dc/elements/1.1/ creator"`
	Subjects   []string `xml:"http://purl.org/dc/elements/1.1/ subject"`
	Dates      []string `xml:"http://purl.org/dc/elements/1.1/ date"`
	Types      []string `xml:"http://purl.org/dc/elements/1.1/ type"`
	Coverage   []string `xml:"http://purl.org/dc/elements/1.1/ coverage"`
	Publishers []string `xml:"http://purl.org/dc/elements/1.1/ publisher"`
	Languages  []string `xml:"http://purl.org/dc/elements/1.1/ language"`
	Rights     []string `xml:"http://purl.org/dc/elements/1.1/ rights"`
}
type record struct {
	Header struct {
		Status  string   `xml:"status,attr"`
		ID      string   `xml:"identifier"`
		Updated string   `xml:"datestamp"`
		Sets    []string `xml:"setSpec"`
	} `xml:"header"`
	Meta *struct {
		DC *dc `xml:"http://www.openarchives.org/OAI/2.0/oai_dc/ dc"`
	} `xml:"metadata"`
}
type batch struct {
	Records []record `xml:"record"`
	Sets    []struct {
		ID   string `xml:"setSpec"`
		Name string `xml:"setName"`
	} `xml:"set"`
	Resume []struct {
		Total  *int   `xml:"completeListSize,attr"`
		Cursor *int   `xml:"cursor,attr"`
		Token  string `xml:",chardata"`
	} `xml:"resumptionToken"`
}
type envelope struct {
	XMLName  xml.Name `xml:"http://www.openarchives.org/OAI/2.0/ OAI-PMH"`
	Date     string   `xml:"responseDate"`
	Requests []struct {
		Endpoint string     `xml:",chardata"`
		Args     []xml.Attr `xml:",any,attr"`
	} `xml:"request"`
	Errors []struct {
		Code string `xml:"code,attr"`
	} `xml:"error"`
	Sets    []batch `xml:"ListSets"`
	Records []batch `xml:"ListRecords"`
	Get     []batch `xml:"GetRecord"`
}

func bad() error          { return fail("invalid_archive", "unexpected archive metadata or mismatched request") }
func stamp(s string) bool { _, err := time.Parse("2006-01-02T15:04:05Z", s); return err == nil }

// encoding/xml does not expand external entities. Reject DTDs, excessive
// nesting, multiple roots and trailing non-whitespace before projection.
func validXML(b []byte) bool {
	return validXMLMetadata(b, "http://www.openarchives.org/OAI/2.0/oai_dc/", "dc")
}
func validXMLMetadata(b []byte, ns, root string) bool {
	d := xml.NewDecoder(bytes.NewReader(b))
	depth, roots, n := 0, 0, 0
	var singleton [21]map[string]bool
	for {
		t, err := d.Token()
		if err == io.EOF {
			return depth == 0 && roots == 1
		}
		if err != nil || n > 150000 {
			return false
		}
		n++
		switch v := t.(type) {
		case xml.Directive:
			return false
		case xml.StartElement:
			if depth == 0 {
				roots++
			}
			depth++
			if depth > 20 || len(v.Attr) > 64 {
				return false
			}
			attrs := map[xml.Name]bool{}
			for _, attr := range v.Attr {
				key := attr.Name
				if attrs[key] || key.Space != "" && (key.Local == "status" || key.Local == "cursor" || key.Local == "completeListSize") {
					return false
				}
				attrs[key] = true
			}
			// XML decoders otherwise silently keep the last singular field.
			if depth <= 5 {
				singleton[depth] = nil
				switch v.Name.Local {
				case "responseDate", "header", "metadata", "identifier", "datestamp", "setSpec", "setName", root:
					if (v.Name.Local != "setSpec" || depth == 4) && !(root == "RDF" && depth == 3 && v.Name.Local == "header") {
						if singleton[depth-1] == nil {
							singleton[depth-1] = map[string]bool{}
						}
						if singleton[depth-1][v.Name.Local] {
							return false
						}
						singleton[depth-1][v.Name.Local] = true
					}
				}
			}
			if depth <= 5 && v.Name.Space != "http://www.openarchives.org/OAI/2.0/" && !(depth == 5 && v.Name.Space == ns && v.Name.Local == root) {
				return false
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(v)) != 0 {
				return false
			}
		}
	}
}
func (d *decoded) oai(a Archive, x stored) error {
	var env envelope
	if !validXML(x.Data) || xml.Unmarshal(x.Data, &env) != nil || !stamp(env.Date) || len(env.Requests) != 1 {
		return bad()
	}
	req := env.Requests[0]
	if req.Endpoint != a.Endpoint && req.Endpoint != strings.Replace(a.Endpoint, "https://", "http://", 1) {
		return bad()
	}
	raw, _ := url.Parse(d.rec.URL)
	want := raw.Query()
	for _, attr := range req.Args {
		k := attr.Name.Local
		if attr.Name.Space != "" || !want.Has(k) || want.Get(k) != attr.Value {
			return bad()
		}
		want.Del(k)
	}
	if len(want) != 0 {
		return bad()
	}
	d.rec.ResponseDate = env.Date
	count := len(env.Records) + len(env.Sets) + len(env.Get)
	if len(env.Errors) > 0 {
		if count != 0 || len(env.Errors) != 1 {
			return bad()
		}
		switch env.Errors[0].Code {
		case "noRecordsMatch":
			if x.Request.Action == "records" {
				return nil
			}
		case "badResumptionToken":
			return fail("continuation_expired", "publisher rejected continuation, restart from a dated query")
		case "idDoesNotExist":
			return fail("not_found", "archive identifier not found")
		}
		return fail("archive_error", "publisher rejected the metadata request")
	}
	if count != 1 {
		return bad()
	}
	q := x.Request
	pages := map[string][]batch{"sets": env.Sets, "records": env.Records, "record": env.Get}[q.Action]
	if len(pages) != 1 {
		return bad()
	}
	p := pages[0]
	n := len(p.Records) + len(p.Sets)
	if n == 0 || n > 500 || (q.Action == "sets") != (len(p.Sets) > 0) || len(p.Sets) > 0 && len(p.Records) > 0 || len(p.Resume) > 1 || q.Action == "record" && (n != 1 || len(p.Resume) > 0) {
		return bad()
	}
	if len(p.Resume) == 1 {
		r := p.Resume[0]
		if r.Total != nil && *r.Total < n || r.Cursor != nil && *r.Cursor < 0 || r.Token != "" && r.Token == x.Token {
			return bad()
		}
		if _, err := address(a, q, r.Token); err != nil {
			return bad()
		}
		d.rec.Total, d.rec.Cursor, d.token = r.Total, r.Cursor, r.Token
	}
	seen := map[string]string{}
	for _, s := range p.Sets {
		if !spec.MatchString(s.ID) || len(s.ID) > 160 || strings.TrimSpace(s.Name) == "" {
			return bad()
		}
		if name, ok := seen[s.ID]; ok {
			if s.Name != name {
				return bad()
			}
			d.rec.Duplicates++
			continue
		}
		seen[s.ID] = s.Name
		item := Item{ID: s.ID, Titles: []string{s.Name}}
		item.clean()
		d.items = append(d.items, item)
	}
	for _, r := range p.Records {
		h := r.Header
		if !validItem(a, h.ID) || seen[h.ID] != "" || !stamp(h.Updated) || q.Identifier != "" && q.Identifier != h.ID || q.From != "" && h.Updated[:10] < q.From || q.Until != "" && h.Updated[:10] > q.Until {
			return bad()
		}
		seen[h.ID] = h.Updated
		if h.Status != "" && h.Status != "deleted" || len(h.Sets) > 128 {
			return bad()
		}
		for _, s := range h.Sets {
			if !spec.MatchString(s) || len(s) > 160 {
				return bad()
			}
		}
		item := Item{ID: h.ID, Updated: h.Updated, Deleted: h.Status == "deleted", Sets: h.Sets}
		if q.Set != "" && (!item.Deleted || len(h.Sets) != 0) && !slices.Contains(h.Sets, q.Set) {
			return bad()
		}
		if item.Deleted {
			if r.Meta != nil {
				return bad()
			}
		} else {
			if r.Meta == nil || r.Meta.DC == nil {
				return bad()
			}
			m := r.Meta.DC
			item.Titles, item.Creators, item.Subjects, item.Dates, item.Types = m.Titles, m.Creators, m.Subjects, m.Dates, m.Types
			item.Coverage, item.Publishers, item.Languages, item.Rights = m.Coverage, m.Publishers, m.Languages, m.Rights
			item.Link = "https://hdl.handle.net/" + h.ID[strings.LastIndexByte(h.ID, ':')+1:]
			item.clean()
		}
		d.items = append(d.items, item)
	}
	return nil
}

var email = regexp.MustCompile("[^[:space:]<>]+@[^[:space:]<>]+")

func (i *Item) fields() []*[]string {
	return []*[]string{&i.Titles, &i.Dates, &i.Creators, &i.Subjects, &i.Types, &i.Coverage, &i.Publishers, &i.Languages, &i.Rights}
}

// Clean every term before matching. A long subject list may contain the only
// occurrence of a query term, even if it is outside the returned preview.
func (i *Item) clean() {
	for _, field := range i.fields() {
		var values []string
		for _, s := range *field {
			if strings.ContainsAny(s, "<&") {
				z := html.NewTokenizer(strings.NewReader(s))
				var text strings.Builder
				for t := z.Next(); t != html.ErrorToken; t = z.Next() {
					if t == html.TextToken {
						text.Write(z.Text())
						text.WriteByte(' ')
					}
				}
				s = text.String()
			}
			s = email.ReplaceAllString(strings.Join(strings.Fields(s), " "), "[contact omitted]")
			if s != "" {
				values = append(values, s)
			}
		}
		*field = values
	}
}

func (i Item) display() Item {
	for _, field := range i.fields() {
		var values []string
		for _, s := range *field {
			if len(values) == 12 {
				i.Truncated = true
				break
			}
			if len([]rune(s)) > 360 {
				s = string([]rune(s)[:359]) + "…"
				i.Truncated = true
			}
			if !slices.Contains(values, s) {
				values = append(values, s)
			}
		}
		*field = values
	}
	return i
}

func (d *decoded) iiif(a Archive, x stored) error {
	var m struct {
		Context string `json:"@context"`
		Type    string `json:"@type"`
		ID      string `json:"@id"`
		Label   string `json:"label"`
		Meta    []struct {
			Label string `json:"label"`
			Value string `json:"value"`
		} `json:"metadata"`
		License     string   `json:"license"`
		Attribution []string `json:"attribution"`
	}
	id := x.Request.Identifier
	alias := map[string]string{"icgc": "cdm21055", "mdc": "cdm21058"}[a.ID]
	if !jsoncheck.UniqueJSON(x.Data) || json.Unmarshal(x.Data, &m) != nil || m.Context != "http://iiif.io/api/presentation/2/context.json" || m.Type != "sc:Manifest" || m.ID != "https://"+alias+".contentdm.oclc.org/iiif/"+id+"/manifest.json" || strings.TrimSpace(m.Label) == "" {
		return bad()
	}
	set, num, _ := strings.Cut(id, ":")
	item := Item{ID: id, Link: strings.TrimSuffix(a.Endpoint, "iiif/2/") + "digital/collection/" + set + "/id/" + num, Sets: []string{set}, Titles: []string{m.Label}, Rights: []string{m.License}}
	for _, p := range m.Meta {
		switch catalog.Normalize(p.Label) {
		case "area geografica":
			item.Coverage = append(item.Coverage, p.Value)
		case "autoria", "autor":
			item.Creators = append(item.Creators, p.Value)
		case "any original", "data document original":
			item.Dates = append(item.Dates, p.Value)
		case "drets", "gestio dels drets", "gestio dels drets europeana":
			item.Rights = append(item.Rights, p.Value)
		case "materia", "materies":
			item.Subjects = append(item.Subjects, p.Value)
		case "tipus de recurs", "tipus":
			item.Types = append(item.Types, p.Value)
		case "llengua":
			item.Languages = append(item.Languages, p.Value)
		case "editor digital", "institucio dipositaria":
			item.Publishers = append(item.Publishers, p.Value)
		}
	}
	item.Rights = append(item.Rights, m.Attribution...)
	item.clean()
	d.items = []Item{item}
	return nil
}
