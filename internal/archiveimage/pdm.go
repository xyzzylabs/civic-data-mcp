package archiveimage

import (
	"bytes"
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
)

// The Public Domain Mark describes status. Only a complete, matching file
// revision with an explicit publisher claim in both scopes can qualify.
// Neither an old date nor the generic MediaWiki "pd" field grants permission.
const pdmMark = "https://creativecommons.org/publicdomain/mark/1.0/"

var (
	pdmArtist   = regexp.MustCompile(`^<bdi><a href="https://www\.wikidata\.org/wiki/(Q[1-9][0-9]*)" class="extiw" title="d:(Q[1-9][0-9]*)"><span title="[\pL -]+ photographer">([\pL\pM .’'-]+)</span></a></bdi>$`)
	pdmSource   = regexp.MustCompile(`^https?://[a-zA-Z0-9.-]+\.[a-zA-Z]+/[a-zA-Z0-9_./~-]+$`)
	pdmText     = regexp.MustCompile(`^[\pL\pN\pM .’'(),:·-]+$`)
	pdmCaution  = regexp.MustCompile(`(?i)(?:\b(?:cc|pd|nc|nd|sa|gfdl|by-sa|fop|otrs|vrt|dmca|do not|not free|non[- ]?free)\b|licen[cs]|llic[eè]n|copy(right|left)|rights|drets|derechos|privac|attribu|public domain|domini[o]? p[uú]blic|permission|prohibit|restrict|restring|fair use|deletion|deleted|disput|warning|trademark|deriv|watermark|anonymous|unknown|consent|freedom of panorama|infring|review|reservation|reserved|commercial|comercial|violation|disclaimer)`)
	pdmRestored = regexp.MustCompile(`^Undeleted in [0-9]{4}$`)
	// Whitelist the whole grammar. Do not hunt for a familiar template inside
	// arbitrary wikitext, a comment, a second license or a derivative notice.
	pdmArticle = regexp.MustCompile(`^==\{\{int:filedesc\}\}==\n\{\{Information\n\|description=\{\{[a-z]{2}\|1=([^|\n{}]+)\}\}\n\|date=([0-9-]+)\n\|source=([^|\n{}]+)\n\|author=\{\{Creator:([^|\n{}]+)\}\}\n+\|permission=\n\|other versions=\n\}\}\n+==\{\{int:license-header\}\}==\n(\{\{PD-old-auto-(?:1923|expired)\|deathyear=([0-9]{4})\}\})\n+((?:\[\[Category:[^\[\]\n]+\]\]\n?)+)$`)
)

// The two category projections and the explicitly assigned subjects must
// agree. Only these machine-generated tags are expected to be absent in text.
func pdmCategories(list []string) (string, map[string]bool) {
	if len(list) == 0 || len(list) > 50 {
		return "", nil
	}
	all, subjects := map[string]bool{}, map[string]bool{}
	scope := ""
	for _, c := range list {
		if all[c] {
			return "", nil
		}
		all[c] = true
		switch c {
		case "CC-PD-Mark", "PD-old missing SDC copyright status":
		case "PD-old-80-expired", "PD-old-100-expired":
			if scope != "" {
				return "", nil
			}
			scope = c
		default:
			if len(c) > 256 || !pdmText.MatchString(c) || strings.TrimSpace(c) != c || pdmCaution.MatchString(c) && !pdmRestored.MatchString(c) {
				return "", nil
			}
			subjects[c] = true
		}
	}
	if !all["CC-PD-Mark"] || len(subjects) == 0 {
		return "", nil
	}
	return scope, subjects
}

// pdmSummary is only a reason to request an exact revision. It never
// authorizes acquisition, even when both generated tags appear in a search.
func pdmSummary(f map[string]string, r Record) bool {
	if f["License"] != "pd" || f["LicenseShortName"] != "Public domain" || f["UsageTerms"] != "Public domain" ||
		f["Copyrighted"] != "False" || f["AttributionRequired"] != "false" {
		return false
	}
	if _, ok := f["Restrictions"]; !ok {
		return false
	}
	for k, v := range f {
		switch k {
		case "License", "LicenseShortName", "UsageTerms", "Copyrighted", "AttributionRequired", "Artist", "Credit", "DateTimeOriginal", "ImageDescription", "Categories":
		case "ObjectName":
			if v != strings.TrimSuffix(r.Title, path.Ext(r.Title)) {
				return false
			}
		case "DateTime":
			timestamp, err := time.Parse(time.RFC3339, r.Uploaded)
			if err != nil || v != timestamp.UTC().Format(time.DateTime) {
				return false
			}
		case "CommonsMetadataExtension":
			if v != "1.2" {
				return false
			}
		case "Restrictions", "Permission", "NonFree", "LicenseUrl", "Attribution", "Assessments":
			if v != "" {
				return false
			}
		default:
			return false
		}
	}
	scope, _ := pdmCategories(strings.Split(f["Categories"], "|"))
	if scope == "" || !validID("commons", r.Identifier) ||
		r.Title != strings.TrimPrefix(r.Identifier, "File:") || pdmCaution.MatchString(r.Title) ||
		r.Original == "" || commonsOriginal(r.Identifier, r.Original) != r.Original ||
		!commonsChecksum.MatchString(r.PublisherSHA1) || r.Bytes <= 0 || r.Bytes > imageLimit ||
		r.Width < 1 || r.Width > 12000 || r.Height < 1 || r.Height > 12000 || r.Width*r.Height > 24000000 {
		return false
	}
	ext := strings.ToLower(r.Title)
	if !strings.HasSuffix(ext, ".jpg") && !strings.HasSuffix(ext, ".jpeg") {
		return false
	}
	if strings.TrimSpace(r.Description) == "" || r.Description != f["ImageDescription"] || !pdmText.MatchString(r.Description) || pdmCaution.MatchString(r.Description) {
		return false
	}
	artist := pdmArtist.FindStringSubmatch(f["Artist"])
	if artist == nil || strings.TrimSpace(r.Author) == "" || artist[1] != artist[2] || artist[3] != r.Author || pdmCaution.MatchString(f["Artist"]) {
		return false
	}
	if !pdmSource.MatchString(r.Attribution) || strings.Contains(r.Attribution, "..") ||
		f["Credit"] != `<a rel="nofollow" class="external free" href="`+r.Attribution+`">`+r.Attribution+`</a>` {
		return false
	}
	if r.DateStatement != f["DateTimeOriginal"] {
		return false
	}
	layout := "2006"
	if len(r.DateStatement) > 4 {
		layout = time.DateOnly
	}
	d, err := time.Parse(layout, r.DateStatement)
	// Deliberately narrow historical corpus for v1. Newer works require review.
	return err == nil && d.Year() >= 1800 && d.Year() < 1923
}

type pdmField struct {
	Value  json.RawMessage
	Source string
	Hidden string
}

type pdmResponse struct {
	Batchcomplete bool
	Query         struct {
		Pages []struct {
			PageID, NS             int64
			Title, ImageRepository string
			ImageInfo              []struct {
				Timestamp, URL, DescriptionURL, DescriptionShortURL, SHA1, Mime string
				Size, Width, Height                                             int
				ExtMetadata                                                     map[string]pdmField
			}
			Categories []struct {
				NS    int
				Title string
			}
			Revisions []struct {
				RevID, ParentID int64
				Slots           struct {
					Main struct{ ContentModel, ContentFormat, Content string }
				}
			}
		}
	}
}

func pdmMetadata(fields map[string]pdmField) (map[string]string, bool) {
	out := map[string]string{}
	for k, v := range fields {
		source := "commons-desc-page"
		switch k {
		case "Categories", "Assessments":
			source = "commons-categories"
		case "License":
			source = "commons-templates"
		case "DateTime", "ObjectName":
			source = "mediawiki-metadata"
		case "CommonsMetadataExtension":
			if string(v.Value) != "1.2" || v.Source != "extension" || v.Hidden != "" {
				return nil, false
			}
			continue
		}
		var s string
		if v.Hidden != "" || v.Source != source || string(v.Value) == "null" || json.Unmarshal(v.Value, &s) != nil {
			return nil, false
		}
		out[k] = s
	}
	return out, true
}

func pdmEvidence(raw []byte, r Record) ([]string, bool) {
	if len(raw) > metadataLimit || !jsoncheck.UniqueJSON(raw) {
		return nil, false
	}
	var response pdmResponse
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&response) != nil || !response.Batchcomplete || len(response.Query.Pages) != 1 {
		return nil, false
	}
	p := response.Query.Pages[0]
	if p.NS != 6 || p.PageID <= 0 || p.Title != r.Identifier || p.ImageRepository != "local" || len(p.ImageInfo) != 1 || len(p.Revisions) != 1 {
		return nil, false
	}
	info := p.ImageInfo[0]
	if info.Mime != "image/jpeg" || info.Size != r.Bytes || info.Width != r.Width || info.Height != r.Height ||
		info.SHA1 != r.PublisherSHA1 || info.Timestamp != r.Uploaded || commonsOriginal(p.Title, info.URL) != r.Original ||
		info.DescriptionURL != r.RecordURL || r.RecordURL != commons+"/wiki/"+url.PathEscape(strings.ReplaceAll(p.Title, " ", "_")) ||
		info.DescriptionShortURL != commons+"/wiki/Special:Redirect/page/"+strconv.FormatInt(p.PageID, 10) {
		return nil, false
	}
	if _, err := time.Parse(time.RFC3339, r.Uploaded); err != nil {
		return nil, false
	}
	fields, ok := pdmMetadata(info.ExtMetadata)
	if !ok || !pdmSummary(fields, r) {
		return nil, false
	}

	names := strings.Split(fields["Categories"], "|")
	scope, subjects := pdmCategories(names)
	if len(names) != len(p.Categories) {
		return nil, false
	}
	expected := map[string]bool{}
	for _, c := range names {
		expected["Category:"+c] = true
	}
	for _, c := range p.Categories {
		if c.NS != 14 || !expected[c.Title] {
			return nil, false
		}
		delete(expected, c.Title)
	}
	rev := p.Revisions[0]
	main := rev.Slots.Main
	if rev.RevID <= 0 || rev.ParentID <= 0 || rev.ParentID >= rev.RevID || main.ContentModel != "wikitext" || main.ContentFormat != "text/x-wiki" || len(main.Content) > 16<<10 {
		return nil, false
	}
	parts := pdmArticle.FindStringSubmatch(main.Content)
	if parts == nil || parts[1] != r.Description || parts[2] != r.DateStatement || parts[3] != r.Attribution || parts[4] != r.Author {
		return nil, false
	}
	death, _ := strconv.Atoi(parts[6])
	work, _ := strconv.Atoi(r.DateStatement[:4])
	// Check for contradictions in the supplied declaration without deriving
	// eligibility from the current date. Replays use the same fixed policy.
	years := 80
	if scope == "PD-old-100-expired" {
		years = 100
	}
	if death < work || death-work > 110 || death+years >= 2026 {
		return nil, false
	}
	for _, line := range strings.Split(strings.TrimSuffix(parts[7], "\n"), "\n") {
		c := strings.TrimSuffix(strings.TrimPrefix(line, "[[Category:"), "]]")
		if !subjects[c] {
			return nil, false
		}
		delete(subjects, c)
	}
	if len(subjects) != 0 {
		return nil, false
	}
	link := commons + "/w/index.php?title=" + url.QueryEscape(strings.ReplaceAll(p.Title, " ", "_")) + "&oldid=" + strconv.FormatInt(rev.RevID, 10)
	return []string{pdmMark, "CC-PD-Mark", scope, "Commons publisher claim for country of origin and United States", parts[5], link, "commons-pdm/v1"}, true
}
