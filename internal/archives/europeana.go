package archives

import (
	"encoding/xml"
	"net/url"
	"regexp"
	"strings"
)

const europeanaProtocol = "OAI-PMH 2.0 / Europeana EDM"
const europeanaPrefix = "http://data.europeana.eu/item/"

var europeanaID = regexp.MustCompile("^http://data[.]europeana[.]eu/item/[0-9]{1,12}/[A-Za-z0-9_~-][A-Za-z0-9_.~-]{0,112}$")

// An EDM ListRecords page can exceed the response budget even for one
// update day. Enumerate headers and leave each GetRecord to the caller.
func europeanaAddress(a Archive, q Request, token string) (string, error) {
	v := url.Values{}
	if q.Query != "" || q.Action != "record" && q.Identifier != "" || q.Action != "records" && (q.Set != "" || q.From != "" || q.Until != "") || a.ID == "bc" && q.Action != "record" {
		return "", invalid("unexpected Europeana action or filters")
	}
	switch q.Action {
	case "sets":
		if a.ID != "europeana" {
			return "", invalid("use europeana to list sets")
		}
		v.Set("verb", "ListSets")
	case "records":
		if a.ID != "europeana" {
			if q.Set != "" && q.Set != a.ExampleSet {
				return "", invalid("expected the archive's Europeana set")
			}
			q.Set = a.ExampleSet
		}
		if len(q.Set) > 12 || !digits.MatchString(q.Set) {
			return "", invalid("use a numeric Europeana setSpec, preserving leading zeros")
		}
		if q.From != "" && !day(q.From) || q.Until != "" && (!day(q.Until) || q.From > q.Until) {
			return "", invalid("expected ordered UTC update days")
		}
		v.Set("verb", "ListIdentifiers")
		v.Set("metadataPrefix", "edm")
		v.Set("set", q.Set)
		if q.From != "" {
			v.Set("from", q.From+"T00:00:00Z")
		}
		if q.Until != "" {
			v.Set("until", q.Until+"T23:59:59Z")
		}
	case "record":
		if token != "" || !europeanaID.MatchString(q.Identifier) || a.ID != "europeana" && !strings.HasPrefix(q.Identifier, europeanaPrefix+a.ExampleSet+"/") {
			return "", invalid("expected a Europeana item identifier for this archive")
		}
		v.Set("verb", "GetRecord")
		v.Set("metadataPrefix", "edm")
		v.Set("identifier", q.Identifier)
	default:
		return "", invalid("unknown Europeana action")
	}
	if token != "" {
		if len(token) > 512 || strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
			return "", invalid("invalid Europeana continuation")
		}
		v = url.Values{"verb": {v.Get("verb")}, "resumptionToken": {token}}
	}
	return a.Endpoint + "?" + v.Encode(), nil
}

type edmResource struct {
	Resource string `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# resource,attr"`
	Text     string `xml:",chardata"`
}
type edmDocument struct {
	XMLName xml.Name `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# RDF"`
	Objects []struct {
		About string `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# about,attr"`
	} `xml:"http://www.europeana.eu/schemas/edm/ ProvidedCHO"`
	Aggregations []struct {
		About         string        `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# about,attr"`
		Objects       []edmResource `xml:"http://www.europeana.eu/schemas/edm/ aggregatedCHO"`
		DataProviders []edmResource `xml:"http://www.europeana.eu/schemas/edm/ dataProvider"`
		License       []edmResource `xml:"http://www.europeana.eu/schemas/edm/ rights"`
		Rights        []edmResource `xml:"http://purl.org/dc/elements/1.1/ rights"`
	} `xml:"http://www.openarchives.org/ore/terms/ Aggregation"`
	Proxies []struct {
		dc
		Created   []string      `xml:"http://purl.org/dc/terms/ created"`
		For       []edmResource `xml:"http://www.openarchives.org/ore/terms/ proxyFor"`
		In        []edmResource `xml:"http://www.openarchives.org/ore/terms/ proxyIn"`
		Europeana []string      `xml:"http://www.europeana.eu/schemas/edm/ europeanaProxy"`
	} `xml:"http://www.openarchives.org/ore/terms/ Proxy"`
}

// Only the linked provider proxy describes the original object. Never
// project titles or dates from enrichment nodes, annotations or media.
func (m edmDocument) project(i *Item) error {
	if len(m.Objects) != 1 || m.Objects[0].About != i.ID || len(m.Aggregations) != 1 {
		return bad()
	}
	agg := m.Aggregations[0]
	if agg.About == "" || len(agg.Objects) != 1 || agg.Objects[0].Resource != i.ID {
		return bad()
	}
	found := false
	for _, p := range m.Proxies {
		if len(p.Europeana) != 1 {
			return bad()
		}
		if p.Europeana[0] == "true" {
			continue
		}
		if found || p.Europeana[0] != "false" || len(p.For) != 1 || p.For[0].Resource != i.ID || len(p.In) != 1 || p.In[0].Resource != agg.About {
			return bad()
		}
		found = true
		i.Titles, i.Creators, i.Subjects, i.Types = p.Titles, p.Creators, p.Subjects, p.Types
		i.Dates = append(p.Dates, p.Created...)
		i.Coverage, i.Publishers, i.Languages, i.Rights = p.Coverage, p.Publishers, p.Languages, p.Rights
		for _, r := range append(agg.Rights, agg.License...) {
			i.Rights = append(i.Rights, r.Text, r.Resource)
		}
	}
	if !found {
		return bad()
	}
	i.clean()
	return nil
}

func (d *decoded) europeana(a Archive, x stored) error {
	type Envelope = envelope
	type Batch = batch
	var env struct {
		Envelope
		IDs []struct {
			Batch
			Headers []struct {
				ID      string   `xml:"identifier"`
				Updated string   `xml:"datestamp"`
				Sets    []string `xml:"setSpec"`
				Status  string   `xml:"status,attr"`
			} `xml:"header"`
		} `xml:"ListIdentifiers"`
	}
	if !validXMLMetadata(x.Data, "http://www.w3.org/1999/02/22-rdf-syntax-ns#", "RDF") || xml.Unmarshal(x.Data, &env) != nil || !stamp(env.Date) || len(env.Requests) != 1 {
		return bad()
	}
	req := env.Requests[0]
	// The published service echoes the base URL without /record/.
	if req.Endpoint != "https://api.europeana.eu/oai" && req.Endpoint != a.Endpoint {
		return bad()
	}
	raw, err := url.Parse(d.rec.URL)
	if err != nil {
		return bad()
	}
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
	q := x.Request
	n := len(env.IDs) + len(env.Sets) + len(env.Get) + len(env.Records)
	if len(env.Errors) > 0 {
		if n != 0 || len(env.Errors) != 1 {
			return bad()
		}
		switch env.Errors[0].Code {
		case "noRecordsMatch":
			if q.Action == "records" {
				return nil
			}
		case "badResumptionToken":
			return fail("continuation_expired", "publisher rejected continuation")
		case "idDoesNotExist":
			return fail("not_found", "archive identifier not found")
		}
		return fail("archive_error", "publisher rejected the metadata request")
	}
	if n != 1 {
		return bad()
	}
	seen := map[string]bool{}
	add := func(id, updated, status string, sets []string) error {
		if !europeanaID.MatchString(id) || seen[id] || status != "" || !stamp(updated) || len(sets) != 1 || !digits.MatchString(sets[0]) || !strings.HasPrefix(id, europeanaPrefix+sets[0]+"/") || q.Set != "" && sets[0] != q.Set || a.ID != "europeana" && sets[0] != a.ExampleSet || q.From != "" && updated[:10] < q.From || q.Until != "" && updated[:10] > q.Until {
			return bad()
		}
		seen[id] = true
		d.items = append(d.items, Item{ID: id, Updated: updated, Sets: sets, HeaderOnly: q.Action == "records", Link: "https://www.europeana.eu/en/item/" + strings.TrimPrefix(id, europeanaPrefix)})
		return nil
	}
	var page batch
	switch {
	case q.Action == "sets" && len(env.Sets) == 1:
		page = env.Sets[0]
		if len(page.Records) != 0 || len(page.Sets) > 2500 {
			return bad()
		}
		for _, s := range page.Sets {
			if !digits.MatchString(s.ID) || len(s.ID) > 12 || seen[s.ID] || strings.TrimSpace(s.Name) == "" {
				return bad()
			}
			seen[s.ID] = true
			item := Item{ID: s.ID, Titles: []string{s.Name}}
			item.clean()
			d.items = append(d.items, item)
		}
	case q.Action == "records" && len(env.IDs) == 1:
		p := env.IDs[0]
		page = p.Batch
		if len(page.Sets)+len(page.Records) > 0 || len(p.Headers) > 500 {
			return bad()
		}
		for _, h := range p.Headers {
			if err := add(h.ID, h.Updated, h.Status, h.Sets); err != nil {
				return err
			}
		}
	case q.Action == "record" && len(env.Get) == 1:
		page = env.Get[0]
		if len(page.Records) != 1 || len(page.Resume)+len(page.Sets) > 0 {
			return bad()
		}
		h := page.Records[0].Header
		var body struct {
			Doc []edmDocument `xml:"GetRecord>record>metadata>RDF"`
		}
		if h.ID != q.Identifier || add(h.ID, h.Updated, h.Status, h.Sets) != nil || xml.Unmarshal(x.Data, &body) != nil || len(body.Doc) != 1 {
			return bad()
		}
		if a.Protocol == bibliotecaProtocol {
			if err := bibliotecaProvider(a, body.Doc[0]); err != nil {
				return err
			}
		}
		return body.Doc[0].project(&d.items[0])
	default:
		return bad()
	}
	if len(d.items) == 0 || len(page.Resume) > 1 {
		return bad()
	}
	if len(page.Resume) == 1 {
		r := page.Resume[0]
		if r.Total != nil && *r.Total < len(d.items) || r.Cursor != nil && *r.Cursor < 0 || r.Token != "" && r.Token == x.Token {
			return bad()
		}
		if _, err := europeanaAddress(a, q, r.Token); err != nil {
			return bad()
		}
		d.rec.Total, d.rec.Cursor, d.token = r.Total, r.Cursor, r.Token
	}
	return nil
}
