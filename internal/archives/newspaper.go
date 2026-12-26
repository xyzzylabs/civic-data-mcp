package archives

import (
	"encoding/json"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
)

const pressFields = "identifier,title,creator,date,year,language,subject,collection,rights,licenseurl,publisher"
const pressRows = 20

var phrase = regexp.MustCompile(`^[\p{L}\p{N}]+( [\p{L}\p{N}]+)*$`)
var newspaperID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}$`)

// Only arithmetic page numbers generated from a verified response are accepted.
// Never fetch publisher-supplied links or arbitrary advanced search expressions.
func pageNumber(token string) (int, error) {
	if token == "" {
		return 1, nil
	}
	page, err := strconv.Atoi(token)
	if err != nil || page < 2 || page > 500 || strconv.Itoa(page) != token {
		return 0, invalid("invalid newspaper page")
	}
	return page, nil
}
func newspaperAddress(a Archive, q Request, token string) (string, error) {
	if q.From != "" || q.Until != "" || q.Set != "" && q.Set != "newspapers" {
		return "", invalid("expected newspaper records or one identifier")
	}
	var term string
	switch q.Action {
	case "records":
		if q.Identifier != "" || utf8.RuneCountInString(q.Query) > 160 || !phrase.MatchString(q.Query) {
			return "", invalid("ia_press records requires one public phrase with letters, digits and spaces")
		}
		term = `"` + q.Query + `"`
	case "record":
		if q.Set != "" || token != "" || q.Query != "" || !newspaperID.MatchString(q.Identifier) {
			return "", invalid("expected one newspaper identifier")
		}
		term = `identifier:"` + q.Identifier + `"`
	default:
		return "", invalid("ia_press supports record and records")
	}
	page, err := pageNumber(token)
	if err != nil {
		return "", err
	}
	v := url.Values{"q": {"collection:newspapers AND " + term}, "fl[]": strings.Split(pressFields, ","), "rows": {strconv.Itoa(pressRows)}, "page": {strconv.Itoa(page)}, "sort[]": {"identifier asc"}, "output": {"json"}}
	return a.Endpoint + "?" + v.Encode(), nil
}

// Internet Archive permits singleton fields as well as arrays.
type pressValues []string

func (p *pressValues) UnmarshalJSON(data []byte) error {
	var s string
	if len(data) > 0 && data[0] == '"' && json.Unmarshal(data, &s) == nil {
		*p = []string{s}
		return nil
	}
	return json.Unmarshal(data, (*[]string)(p))
}

type pressDoc struct {
	Identifier                                                                         string
	Title, Creator, Subject, Publisher, Date, Language, Collection, Rights, LicenseURL pressValues
	Year                                                                               json.Number
}

func (d *decoded) newspaper(a Archive, x stored) error {
	var body struct {
		Header struct {
			Status *int
			Params struct {
				Qin, Fields, Sort, WT string
				Rows, Start           *int
			}
		} `json:"responseHeader"`
		Response struct {
			NumFound, Start *int
			Docs            []pressDoc
		}
	}
	if !jsoncheck.UniqueJSON(x.Data) || json.Unmarshal(x.Data, &body) != nil {
		return bad()
	}
	p, r := body.Header.Params, body.Response
	u, err := url.Parse(d.rec.URL)
	page, e := pageNumber(x.Token)
	pos := (page - 1) * pressRows
	if err != nil || e != nil || body.Header.Status == nil || *body.Header.Status != 0 || html.UnescapeString(p.Qin) != u.Query().Get("q") || p.Fields != pressFields || p.Sort != "identifier asc" || p.WT != "json" || p.Rows == nil || *p.Rows != pressRows || p.Start == nil || *p.Start != pos || r.Start == nil || *r.Start != pos || r.NumFound == nil || *r.NumFound < pos || r.Docs == nil || len(r.Docs) != min(pressRows, *r.NumFound-pos) {
		return bad()
	}
	if x.Request.Action == "record" && *r.NumFound == 0 {
		return fail("not_found", "newspaper identifier not found")
	}
	if x.Request.Action == "record" && *r.NumFound != 1 {
		return bad()
	}
	seen := map[string]bool{}
	for _, v := range r.Docs {
		if !newspaperID.MatchString(v.Identifier) || seen[v.Identifier] || !slices.Contains(v.Collection, "newspapers") || x.Request.Identifier != "" && x.Request.Identifier != v.Identifier {
			return bad()
		}
		seen[v.Identifier] = true
		i := Item{ID: v.Identifier, Link: "https://archive.org/details/" + v.Identifier, Titles: v.Title, Sets: []string{"newspapers"}, Types: []string{"Newspapers"}, Subjects: v.Subject, Creators: v.Creator, Dates: v.Date, Publishers: v.Publisher, Languages: v.Language, Rights: append(v.Rights, v.LicenseURL...)}
		if yearRE.MatchString(v.Year.String()) {
			i.Dates = append(i.Dates, v.Year.String())
		}
		i.clean()
		if len(i.Titles) == 0 {
			return bad()
		}
		d.items = append(d.items, i)
	}
	d.rec.Total, d.rec.Cursor = r.NumFound, r.Start
	if pos+len(r.Docs) < *r.NumFound && page < 500 {
		d.token = strconv.Itoa(page + 1)
	}
	return nil
}
