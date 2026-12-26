package archiveimage

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

var (
	terms       = regexp.MustCompile(`^[\pL\pN][\pL\pN\pM ·'’,-]*$`)
	alias       = regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}$`)
	year        = regexp.MustCompile(`^[1-9][0-9]{3}$`)
	iiifID      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}:[0-9]{1,12}$`)
	file        = regexp.MustCompile(`^File:[\pL\pN\pM .,_()'’·+&-]+$`)
	archiveTool = archives.CaptureTool()
	pace        = make(chan struct{}, 1)
)

const (
	icgc          = "https://cartotecadigital.icgc.cat"
	mdc           = "https://mdc.csuc.cat"
	commons       = "https://commons.wikimedia.org"
	metadataLimit = 2 << 20
	imageLimit    = 16 << 20
)

func validID(a, id string) bool {
	switch a {
	case "icgc", "mdc":
		return iiifID.MatchString(id)
	case "commons":
		return len(id) <= 260 && file.MatchString(id) && strings.Contains(id, ".") && !strings.Contains(id, "..")
	}
	return false
}
func catalogHost(a string) string {
	if a == "mdc" {
		return mdc
	}
	return icgc
}

func normalize(s string) string { return strings.ReplaceAll(s, "_", " ") }
func (s Search) address() (string, error) {
	if s.RightsDetail && (s.Archive != "commons" || s.Identifier == "") || s.Category == "" && s.Start != "" {
		return "", invalid("rights_detail requires an exact Commons file. category_start requires a category")
	}
	if s.Category != "" {
		if s.Archive != "commons" || !terms.MatchString(s.Category) || len(s.Category) > 240 || s.Start != "" && (!terms.MatchString(s.Start) || len(s.Start) > 120) || s.Query != "" || s.Place != "" || s.Page != 1 || s.Limit < 1 || s.Limit > 20 || s.Identifier != "" || s.Collection != "" || s.From != "" || s.Until != "" {
			return "", invalid("use one public Commons category and optional sort-key start on page 1")
		}
	} else if s.Identifier != "" {
		if !validID(s.Archive, s.Identifier) || s.Query != "" || s.Place != "" || s.From != "" || s.Until != "" || s.Collection != "" || s.Limit != 0 || s.Page != 0 {
			return "", invalid("use an exact public identifier alone")
		}
		if s.Archive != "commons" {
			return catalogHost(s.Archive) + "/iiif/2/" + s.Identifier + "/manifest.json", nil
		}
	} else {
		if s.Archive != "icgc" && s.Archive != "mdc" && s.Archive != "commons" || (s.Query == "" && s.Place == "") || s.Limit < 1 || s.Limit > 20 || s.Page < 1 || s.Page > 25 {
			return "", invalid("expected public ICGC, MDC or Commons keywords or place, page 1 to 25 and limit 1 to 20")
		}
		for _, v := range []string{s.Query, s.Place} {
			if v != "" && (!terms.MatchString(v) || len(v) > 320) {
				return "", invalid("use plain public words or place names")
			}
		}
		if s.Collection != "" && (!alias.MatchString(s.Collection) || s.Archive == "commons") || (s.From != "" || s.Until != "") && (s.Archive != "icgc" || !year.MatchString(s.From) || !year.MatchString(s.Until) || s.From > s.Until) {
			return "", invalid("ICGC and MDC accept a collection. Only ICGC accepts ordered from and until years")
		}
	}
	if s.Archive == "commons" {
		v := url.Values{"action": {"query"}, "format": {"json"}, "formatversion": {"2"}, "prop": {"imageinfo"}, "iiprop": {"url|size|timestamp|extmetadata|mime|sha1"}}
		if s.Identifier != "" {
			v.Set("titles", normalize(s.Identifier))
			if s.RightsDetail {
				v.Set("prop", "imageinfo|categories|revisions")
				v.Set("rvprop", "ids|content")
				v.Set("rvslots", "main")
				v.Set("cllimit", "50")
			}
		} else if s.Category != "" {
			v.Set("generator", "categorymembers")
			v.Set("gcmtitle", "Category:"+s.Category)
			v.Set("gcmnamespace", "6")
			v.Set("gcmlimit", strconv.Itoa(s.Limit))
			if s.Start != "" {
				v.Set("gcmstartsortkeyprefix", s.Start)
			}
		} else {
			v.Set("generator", "search")
			v.Set("gsrsearch", strings.TrimSpace(s.Query+" "+s.Place))
			v.Set("gsrnamespace", "6")
			v.Set("gsrlimit", strconv.Itoa(s.Limit))
			if s.Page > 1 {
				v.Set("gsroffset", strconv.Itoa((s.Page-1)*s.Limit))
			}
		}
		return commons + "/w/api.php?" + v.Encode(), nil
	}
	base := catalogHost(s.Archive) + "/digital/api/search/"
	if s.Collection != "" {
		base += "collection/" + s.Collection + "/"
	}
	var fields, values, modes, conns []string
	add := func(field, value string) {
		if value == "" {
			return
		}
		fields = append(fields, field)
		values = append(values, url.PathEscape(value))
		modes = append(modes, "all")
		conns = append(conns, "and")
	}
	if s.Archive == "mdc" {
		// MDC collections use different metadata fields. Use the shared all-fields
		// index for both keywords and place, without assuming ICGC field names.
		add("all", strings.TrimSpace(s.Query+" "+s.Place))
	} else {
		add("all", s.Query)
		add("coveraa", s.Place)
	}
	if s.From != "" {
		d := s.From
		if s.From != s.Until {
			d += "-" + s.Until
		}
		add("datea", d)
	}
	return base + "searchterm/" + strings.Join(values, "!") + "/field/" + strings.Join(fields, "!") + "/mode/" + strings.Join(modes, "!") + "/conn/" + strings.Join(conns, "!") + "/maxRecords/" + strconv.Itoa(s.Limit) + "/page/" + strconv.Itoa(s.Page), nil
}

func fetch(ctx context.Context, u string, limit int64) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case pace <- struct{}{}:
	}
	time.AfterFunc(time.Second, func() { <-pace })
	b, err := publichttp.ReadPortal(ctx, u, limit)
	var moved *publichttp.PortalLocation
	if errors.As(err, &moved) {
		return nil, fail("fetch_failed", "archive redirect refused")
	}
	return b, err
}

func search(ctx context.Context, root string, q Search) (Page, error) {
	if q.Identifier == "" {
		if q.Page == 0 {
			q.Page = 1
		}
		if q.Limit == 0 {
			q.Limit = 5
		}
	}
	u, err := q.address()
	if err != nil {
		return Page{}, err
	}
	if q.DryRun {
		return Page{Archive: q.Archive, MetadataURL: u, Rows: []Record{}, DryRun: true, Note: "Preview only. No request or write."}, nil
	}
	if q.Identifier != "" && q.Archive != "commons" {
		// Preserve capture_archive's metadata-only contract and existing store so
		// selected records become visible to search_history and search_timeline.
		args, _ := json.Marshal(archives.Request{Archive: q.Archive, Action: "record", Identifier: q.Identifier})
		reply, err := archiveTool.RunContext(ctx, root, args)
		if err != nil {
			return Page{}, err
		}
		return manifest(ctx, root, reply.(archives.Page).CaptureID)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	raw, err := fetch(ctx, u, metadataLimit)
	if err != nil {
		return Page{}, err
	}
	x := entry{Schema: version, Search: &q, Data: raw, Access: today()}
	if _, err := parsePage(q, x.Data, "", x.Access); err != nil {
		return Page{}, err
	}
	return save(ctx, root, x)
}

func parsePage(q Search, raw []byte, id, access string) (Page, error) {
	u, err := q.address()
	if err != nil || q.DryRun || len(raw) > metadataLimit || !jsoncheck.UniqueJSON(raw) {
		return Page{}, bad()
	}
	p := Page{ID: id, Metadata: id, Archive: q.Archive, MetadataURL: u, SHA: snapshot.Hash(raw), AccessDate: access, Rows: []Record{}, Note: note}
	if q.Archive == "commons" {
		if err := p.commons(q, raw); err != nil {
			return Page{}, err
		}
		return p, nil
	}
	if q.Archive != "icgc" && q.Archive != "mdc" || q.Identifier != "" {
		return Page{}, bad()
	}
	var x struct {
		Total *int `json:"totalResults"`
		Items []struct {
			Alias  string `json:"collectionAlias"`
			ID     string `json:"itemId"`
			Title  string
			Fields []struct{ Field, Value string } `json:"metadataFields"`
		}
	}
	if json.Unmarshal(raw, &x) != nil || x.Total == nil || *x.Total < 0 || x.Items == nil || len(x.Items) > q.Limit || len(x.Items) > *x.Total {
		return Page{}, bad()
	}
	p.PublisherTotal = x.Total
	if *x.Total > q.Limit*q.Page && q.Page < 25 {
		p.Next = q.Page + 1
	}
	for _, i := range x.Items {
		id := i.Alias + ":" + i.ID
		if !validID("icgc", id) || q.Collection != "" && q.Collection != i.Alias {
			return Page{}, bad()
		}
		if plain(i.Title) == "" {
			if q.Archive == "mdc" {
				p.Untitled++
				continue
			}
			return Page{}, bad()
		}
		r := Record{Identifier: id, Title: plain(i.Title), RecordURL: catalogHost(q.Archive) + "/digital/collection/" + i.Alias + "/id/" + i.ID, Review: "Inspect the exact IIIF identifier before requesting media."}
		for _, v := range i.Fields {
			switch v.Field {
			case "descri":
				if q.Archive == "mdc" {
					r.Description = plain(v.Value)
				}
			case "creato":
				r.Author = plain(v.Value)
			case "date", "datea":
				r.WorkDate = plain(v.Value)
			case "coveraa":
				r.Place = plain(v.Value)
			}
		}
		p.Rows = append(p.Rows, r)
	}
	return p, nil
}
