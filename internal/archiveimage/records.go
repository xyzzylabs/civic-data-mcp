package archiveimage

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"golang.org/x/net/html"
)

func plain(value string) string {
	t := html.NewTokenizer(strings.NewReader(value))
	var result []string
	for {
		switch t.Next() {
		case html.ErrorToken:
			text := strings.Join(strings.Fields(strings.Join(result, " ")), " ")
			if v := []rune(text); len(v) > 1024 {
				return string(v[:1023]) + "…"
			}
			return text
		case html.TextToken:
			result = append(result, string(t.Text()))
		}
	}
}

var cc = regexp.MustCompile(`^https?://creativecommons\.org/(publicdomain/(mark|zero)/1\.0|licenses/by(-sa)?/(2\.0|2\.5|3\.0|4\.0))(/(deed\.[A-Za-z-]+)?)?$`)

func license(s string) string {
	m := cc.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return ""
	}
	switch m[1] {
	case "publicdomain/mark/1.0":
		return "PDM-1.0"
	case "publicdomain/zero/1.0":
		return "CC0-1.0"
	}
	return "CC-BY" + strings.ToUpper(m[3]) + "-" + m[4]
}

func (r *Record) eligibility(ok bool) {
	switch {
	case r.Original == "" || r.Width <= 0 || r.Height <= 0:
		r.Review = "No supported single JPEG original on a verified service."
	case r.License == "" || !ok:
		r.Review = "Missing, restricted, ambiguous or unsupported rights. Inspect the publisher record."
	case strings.HasPrefix(r.License, "CC-BY") && r.Author == "" && r.Attribution == "":
		r.Review = "Missing attribution for a license requiring credit."
	default:
		r.Eligible = true
	}
}

func manifest(ctx context.Context, root, id string) (Page, error) {
	var p Page
	err := archives.VisitDescriptions(ctx, root, "", id, "", func(a archives.Archive, c archives.Receipt, i archives.Item) error {
		if a.ID != "icgc" && a.ID != "mdc" || p.ID != "" {
			return invalid("expected an ICGC or MDC manifest")
		}
		var err error
		p, err = manifestPage(root, a, c, i)
		return err
	})
	if err == nil && p.ID == "" {
		err = bad()
	}
	return p, err
}

func manifestPage(root string, a archives.Archive, c archives.Receipt, i archives.Item) (Page, error) {
	id := c.CaptureID
	b, err := loadFile(root, "archive-pages", id+".json", 3<<20, id)
	if err != nil {
		return Page{}, err
	}
	var x struct{ Data []byte }
	if json.Unmarshal(b, &x) != nil || snapshot.Hash(x.Data) != c.SHA256 || !day(c.AccessDate) {
		return Page{}, bad()
	}
	r, err := iiif(a.ID, i.ID, i.Link, x.Data)
	if err != nil {
		return Page{}, err
	}
	return Page{ID: id, Metadata: id, Archive: a.ID, MetadataURL: c.URL, AccessDate: c.AccessDate, SHA: c.SHA256, Rows: []Record{r}, Note: note}, nil
}

// The outer manifest has already passed archives.VisitDescriptions. Bind
// the only supported image service to the approved source and exact record.
func iiif(a, id, record string, raw []byte) (Record, error) {
	var m struct {
		Label, License string
		Attribution    []string
		Metadata       []struct{ Label, Value string }
		Sequences      []struct {
			Canvases []struct {
				Images []struct {
					Resource struct {
						ID      string `json:"@id"`
						Service struct {
							ID string `json:"@id"`
						}
						Width, Height int
						Format        string
					}
				}
			}
		}
	}
	if json.Unmarshal(raw, &m) != nil || m.Label == "" {
		return Record{}, bad()
	}
	r := Record{Identifier: id, Title: plain(m.Label), RecordURL: record}
	ok := true
	rights := func(v string) {
		if v == "" {
			return
		}
		v = strings.TrimSpace(v)
		if !slices.Contains(r.Rights, v) {
			r.Rights = append(r.Rights, plain(v))
		}
		tag := license(v)
		if tag == "" || r.License != "" && tag != r.License {
			ok = false
			return
		}
		r.License = tag
	}
	rights(m.License)
	var credit []string
	for _, v := range m.Attribution {
		if strings.Contains(v, "creativecommons.org") {
			rights(v)
		} else if strings.TrimSpace(v) != "" {
			credit = append(credit, plain(v))
			// No unstructured attribution policy has been reviewed for these IIIF publishers.
			ok = false
		}
	}
	for _, v := range m.Metadata {
		switch catalog.Normalize(v.Label) {
		case "drets", "gestio dels drets europeana", "gestio dels drets":
			rights(v.Value)
		case "permis d us":
			permission := plain(v.Value)
			credit = append(credit, permission)
		case "editor digital", "institucio dipositaria":
			credit = append(credit, plain(v.Value))
		case "autor", "autoria":
			r.Author = plain(v.Value)
		case "altres autors", "altres autories":
			r.Contributors = plain(v.Value)
		case "descripcio":
			r.Description = plain(v.Value)
		case "area geografica":
			r.Place = plain(v.Value)
		case "any original", "data document original":
			r.WorkDate = plain(v.Value)
		case "disponible des de":
			r.Available = plain(v.Value)
		}
	}
	r.Attribution = strings.Join(credit, " · ")
	if len(r.Attribution) > 8192 || len(r.Rights) > 8 {
		return Record{}, bad()
	}
	if len(m.Sequences) == 1 && len(m.Sequences[0].Canvases) == 1 && len(m.Sequences[0].Canvases[0].Images) == 1 {
		resource := m.Sequences[0].Canvases[0].Images[0].Resource
		host := map[string]string{"icgc": "cdm21055", "mdc": "cdm21058"}[a]
		service := "https://" + host + ".contentdm.oclc.org/iiif/2/" + id
		if resource.Service.ID == service && resource.ID == service+"/full/full/0/default.jpg" && resource.Format == "image/jpeg" {
			r.Original = resource.ID
			r.Width, r.Height = resource.Width, resource.Height
		}
	}
	if strings.HasPrefix(r.License, "CC-BY") && r.Author == "" {
		ok = false
	}
	r.eligibility(ok && scopedRights(raw, r.License))
	return r, nil
}

var commonsChecksum = regexp.MustCompile(`^[a-f0-9]{40}$`)

var uploadPath = regexp.MustCompile(`^/wikipedia/commons/([a-f0-9])/([a-f0-9]{2})/([^/]+)$`)

func commonsOriginal(id, raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "upload.wikimedia.org" || u.User != nil || u.Fragment != "" {
		return ""
	}
	parts := uploadPath.FindStringSubmatch(u.Path)
	if parts == nil || parts[1] != parts[2][:1] || !validID("commons", id) || normalize(parts[3]) != strings.TrimPrefix(normalize(id), "File:") {
		return ""
	}
	// Discard tracking parameters rather than forwarding arbitrary query fields.
	u.RawQuery = ""
	u.ForceQuery = false
	return u.String()
}

// ErrCommonsBusy signals publisher back pressure without changing the existing tool code.
var ErrCommonsBusy = fail("fetch_failed", "Commons search is busy. Retry later.")

func (p *Page) commons(q Search, raw []byte) error {
	var response struct {
		BatchComplete bool
		Error         *struct{ Code string }
		Continue      *struct {
			Offset int `json:"gsroffset"`
		}
		Query struct {
			Pages []struct {
				Title     string
				NS, Index int
				Missing   bool
				ImageInfo []struct {
					URL, Mime, Timestamp, SHA1 string
					Width, Height, Size        int
					Extmetadata                map[string]struct{ Value json.RawMessage }
				}
			}
		}
	}
	if json.Unmarshal(raw, &response) != nil {
		return bad()
	}
	if response.Error != nil {
		if response.Error.Code == "cirrussearch-too-busy-error" {
			return ErrCommonsBusy
		}
		return fail("fetch_failed", "Commons did not return results")
	}
	pages := response.Query.Pages
	if pages == nil && !response.BatchComplete {
		return bad()
	}
	sort.SliceStable(pages, func(i, j int) bool { return pages[i].Index < pages[j].Index })
	if q.Identifier != "" && len(pages) != 1 || q.Identifier == "" && len(pages) > q.Limit {
		return bad()
	}
	// The legacy exact-file projection is part of existing package
	// bytes, including its continuation field. Never follow it for a detail.
	if !q.RightsDetail && q.Category == "" && response.Continue != nil && q.Page < 25 && response.Continue.Offset == q.Page*q.Limit {
		p.Next = q.Page + 1
	}
	for _, v := range pages {
		if v.Missing {
			if q.Identifier != "" {
				return fail("not_found", "no Commons file with this title")
			}
			continue
		}
		if v.NS != 6 || q.Identifier != "" && normalize(v.Title) != normalize(q.Identifier) {
			return bad()
		}
		if len(v.ImageInfo) != 1 {
			continue
		}
		info := v.ImageInfo[0]
		validFields := true
		for key := range info.Extmetadata {
			switch key {
			case "LicenseShortName", "LicenseUrl", "License", "Restrictions", "UsageTerms", "Copyrighted", "AttributionRequired", "Permission", "NonFree", "Attribution":
			default:
				field := catalog.Normalize(key)
				if rightsField(field) || strings.Contains(field, "permission") || strings.Contains(field, "restrict") || strings.Contains(field, "nonfree") {
					validFields = false
				}
			}
		}
		rawField := func(name string) string {
			var s string
			if field, found := info.Extmetadata[name]; found && (json.Unmarshal(field.Value, &s) != nil || string(field.Value) == "null") {
				validFields = false
			}
			return s
		}
		ext := func(name string) string { return plain(rawField(name)) }

		r := Record{Identifier: v.Title, Title: strings.TrimPrefix(v.Title, "File:"), Description: ext("ImageDescription"), Author: ext("Artist"), DateStatement: ext("DateTimeOriginal"), Uploaded: info.Timestamp, Attribution: ext("Attribution"), RecordURL: commons + "/wiki/" + url.PathEscape(strings.ReplaceAll(v.Title, " ", "_")), Width: info.Width, Height: info.Height, Bytes: info.Size, PublisherSHA1: info.SHA1}
		if r.Attribution == "" {
			r.Attribution = ext("Credit")
		}
		if info.Mime == "image/jpeg" {
			r.Original = commonsOriginal(v.Title, info.URL)
		}
		for _, field := range []string{"LicenseShortName", "LicenseUrl", "Restrictions", "UsageTerms"} {
			if s := ext(field); s != "" && !slices.Contains(r.Rights, s) {
				r.Rights = append(r.Rights, s)
			}
		}
		r.License = license(rawField("LicenseUrl"))
		declared := strings.ToUpper(rawField("License"))
		expected := r.License
		if r.License == "CC0-1.0" {
			expected = "CC0"
		}
		short := strings.ReplaceAll(strings.ToUpper(rawField("LicenseShortName")), " ", "-")
		ok := expected != "PDM-1.0" && declared == expected && declared != "" && short == expected && rawField("Restrictions") == "" && rawField("NonFree") == ""
		if credit := rawField("AttributionRequired"); credit != "" && credit != strconv.FormatBool(strings.HasPrefix(r.License, "CC-BY")) {
			ok = false
		}
		if copyrighted := rawField("Copyrighted"); copyrighted != "" && copyrighted != "True" && (copyrighted != "False" || r.License != "CC0-1.0") {
			ok = false
		}
		if !commonsPermission(rawField("Permission"), r.License, ext("Attribution")) {
			ok = false
		}
		if strings.HasPrefix(r.License, "CC-BY") && r.Author == "" && ext("Attribution") == "" {
			ok = false
		}
		usage := rawField("UsageTerms")
		// A category marker is only a signal to inspect the exact revision.
		// Never authorize from a search result or a generic public-domain label.
		if declared == "PD" && validFields && r.Original != "" && r.License == "" && info.Size > 0 && info.Size <= imageLimit && commonsChecksum.MatchString(info.SHA1) {
			fields := map[string]string{}
			for k := range info.Extmetadata {
				if k != "CommonsMetadataExtension" {
					fields[k] = rawField(k)
				}
			}
			if validFields && pdmSummary(fields, r) {
				if q.RightsDetail {
					if proof, okProof := pdmEvidence(raw, r); okProof {
						r.Rights = append(r.Rights, proof...)
						r.License = "PDM-1.0"
						ok = true
					}
				} else {
					r.PDMReview = true
				}
			}
		}
		r.eligibility(ok && validFields && (r.License == "PDM-1.0" && q.RightsDetail && declared == "PD" || commonsRights(r.License, usage)))
		if r.Eligible && (info.Size <= 0 || info.Size > imageLimit || !commonsChecksum.MatchString(info.SHA1)) {
			r.Eligible = false
			r.Review = "Missing publisher checksum or file size outside the acquisition budget."
		}
		if !r.Eligible && !q.RightsDetail {
			if list := rawField("Categories"); len(list) <= 4096 && list != "" {
				r.Categories = strings.Split(list, "|")
			}
		}
		p.Rows = append(p.Rows, r)
	}
	return nil
}
