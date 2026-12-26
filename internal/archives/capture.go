package archives

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	folder      = "archive-pages"
	version     = "archive-metadata/v1"
	maxResponse = 2 << 20
	maxFile     = 3 << 20
	maxScan     = 48 << 20
)

var (
	spec       = regexp.MustCompile("^[A-Za-z0-9._~-]+(:[A-Za-z0-9._~-]+)*$")
	digits     = regexp.MustCompile("^[0-9]+$")
	manifestID = regexp.MustCompile("^[A-Za-z0-9_-]{1,60}:[0-9]{1,12}$")
	yearRE     = regexp.MustCompile("^[0-9]{4}$")
)

type stored struct {
	Version    string  `json:"version"`
	Request    Request `json:"request"`
	Token      string  `json:"token,omitempty"`
	AccessDate string  `json:"access_date"`
	Data       []byte  `json:"data"`
}
type decoded struct {
	rec   Receipt
	items []Item
	token string
}

func day(s string) bool { d, err := time.Parse(time.DateOnly, s); return err == nil && d.Year() > 0 }
func validItem(a Archive, id string) bool {
	if a.Protocol == bibliotecaProtocol {
		return bibliotecaID(a, id)
	}
	if a.Protocol == europeanaProtocol {
		return europeanaID.MatchString(id)
	}
	if a.Protocol == iiifProtocol {
		return manifestID.MatchString(id)
	}
	prefix, _, _ := strings.Cut(a.ExampleItem, "/")
	suffix, ok := strings.CutPrefix(id, prefix+"/")
	return ok && len(suffix) <= 20 && digits.MatchString(suffix)
}

func address(a Archive, q Request, token string) (string, error) {
	if q.Archive != a.ID || q.Previous != "" || q.Action == "next" {
		return "", invalid("expected an archive action")
	}
	if a.ID == "ia_press" {
		return newspaperAddress(a, q, token)
	}
	if q.Query != "" {
		return "", invalid("query is only supported for ia_press records")
	}
	switch a.Protocol {
	case bibliotecaProtocol:
		return bibliotecaAddress(a, q, token)
	case europeanaProtocol:
		return europeanaAddress(a, q, token)
	case municipalProtocol:
		return municipalAddress(a, q, token)
	}
	if a.ID == "trencadis" {
		return trencadisAddress(a, q, token)
	}
	hasFilters := q.From != "" || q.Until != "" || q.Set != ""
	if q.Action != "records" && hasFilters || q.Action != "record" && q.Identifier != "" {
		return "", invalid("unexpected filters for this archive action")
	}
	if a.Protocol == iiifProtocol {
		if q.Action != "record" || token != "" || !validItem(a, q.Identifier) {
			return "", invalid("IIIF requires record and a collection:number identifier")
		}
		return a.Endpoint + q.Identifier + "/manifest.json", nil
	}
	v := url.Values{}
	switch q.Action {
	case "sets":
		v.Set("verb", "ListSets")
	case "records":
		v.Set("verb", "ListRecords")
		v.Set("metadataPrefix", "oai_dc")
		if q.Set != "" {
			if len(q.Set) > 160 || !spec.MatchString(q.Set) {
				return "", invalid("invalid setSpec")
			}
			v.Set("set", q.Set)
		}
		if q.From != "" && !day(q.From) || q.Until != "" && !day(q.Until) || q.Until != "" && q.From > q.Until {
			return "", invalid("expected ordered UTC update days")
		}
		if q.From != "" {
			v.Set("from", q.From+"T00:00:00Z")
		}
		if q.Until != "" {
			v.Set("until", q.Until+"T23:59:59Z")
		}
	case "record":
		if token != "" || !validItem(a, q.Identifier) {
			return "", invalid("use an OAI identifier from this archive")
		}
		v.Set("verb", "GetRecord")
		v.Set("metadataPrefix", "oai_dc")
		v.Set("identifier", q.Identifier)
	default:
		return "", invalid("unknown archive action")
	}
	if token != "" {
		if len(token) > 512 || strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
			return "", invalid("invalid archive continuation")
		}
		v = url.Values{"verb": {v.Get("verb")}, "resumptionToken": {token}}
	}
	return a.Endpoint + "?" + v.Encode(), nil
}

type reader func(context.Context, string, int64) ([]byte, error)

func capture(ctx context.Context, root string, q Request, read reader, now func() time.Time) (Page, error) {
	a, ok := lookup(q.Archive)
	if !ok {
		return Page{}, invalid("unknown archive")
	}
	dry := q.DryRun
	q.DryRun = false
	var token string
	if q.Action == "next" {
		if q.Query != "" || q.Set != "" || q.From != "" || q.Until != "" || q.Identifier != "" {
			return Page{}, invalid("next requires only archive and previous_capture_id")
		}
		budget := int64(maxFile)
		prev, d, err := load(root, q.Previous, &budget)
		if err != nil {
			return Page{}, err
		}
		if prev.Request.Archive != a.ID || d.token == "" {
			return Page{}, invalid("no continuation for this archive")
		}
		q, token = prev.Request, d.token
	}
	raw, err := address(a, q, token)
	if err != nil {
		return Page{}, err
	}
	if dry {
		return Page{Receipt: Receipt{Archive: a.ID, URL: raw, Kind: kind(q)}, DryRun: true, Note: "Preview only. The publisher chooses page size. No request or local write."}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	b, err := read(ctx, raw, maxResponse)
	if err != nil {
		var moved *publichttp.PortalLocation
		if errors.As(err, &moved) {
			return Page{}, fail("fetch_failed", "archive redirect refused")
		}
		return Page{}, err
	}
	x := stored{version, q, token, now().UTC().Format(time.DateOnly), b}
	data, err := json.Marshal(x)
	if err != nil || len(data) > maxFile {
		return Page{}, fail("budget_exceeded", "archive capture too large")
	}
	id := snapshot.Hash(data)
	d, err := decode(x, id)
	if err != nil {
		return Page{}, err
	}
	if err = ctx.Err(); err != nil {
		return Page{}, err
	}
	if err = save(root, id, data); err != nil {
		return Page{}, err
	}
	return preview(d.rec, d.items), nil
}
func kind(q Request) string {
	if q.Action == "sets" {
		return "sets"
	}
	return "records"
}
func decode(x stored, id string) (decoded, error) {
	a, ok := lookup(x.Request.Archive)
	if !ok || x.Version != version || x.Request.DryRun || !day(x.AccessDate) || len(x.Data) == 0 || len(x.Data) > maxResponse {
		return decoded{}, fail("invalid_capture", "invalid archive page")
	}
	raw, err := address(a, x.Request, x.Token)
	if err != nil {
		return decoded{}, err
	}
	d := decoded{rec: Receipt{Archive: a.ID, CaptureID: id, URL: raw, AccessDate: x.AccessDate, Bytes: len(x.Data), SHA256: snapshot.Hash(x.Data), Kind: kind(x.Request)}}
	switch {
	case a.ID == "ia_press":
		err = d.newspaper(a, x)
	case a.ID == "trencadis":
		err = d.trencadis(a, x)
	case a.Protocol == municipalProtocol:
		err = d.municipal(a, x)
	case a.Protocol == bibliotecaProtocol:
		err = d.biblioteca(a, x)
	case a.Protocol == europeanaProtocol:
		err = d.europeana(a, x)
	case a.Protocol == iiifProtocol:
		err = d.iiif(a, x)
	default:
		err = d.oai(a, x)
	}
	if err != nil {
		return decoded{}, err
	}
	d.rec.Items = len(d.items)
	d.rec.More = d.token != ""
	for i := range d.items {
		d.items[i].Archive, d.items[i].CaptureID = a.ID, id
	}
	return d, nil
}

func save(root, id string, b []byte) error {
	dir := filepath.Join(root, folder)
	problem := fail("store_error", "cannot install private archive capture")
	if os.MkdirAll(dir, 0700) != nil {
		return problem
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return problem
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return problem
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if e := f.Close(); err != nil || e != nil || os.Chmod(f.Name(), 0400) != nil {
		return problem
	}
	if err = os.Link(f.Name(), filepath.Join(dir, id+".json")); err != nil && !os.IsExist(err) {
		return problem
	}
	budget := int64(maxFile)
	_, _, err = load(root, id, &budget)
	return err
}
func load(root, id string, budget *int64) (stored, decoded, error) {
	var x stored
	if !snapshot.DigestPattern.MatchString(id) {
		return x, decoded{}, invalid("expected archive capture ID")
	}
	dir := filepath.Join(root, folder)
	path := filepath.Join(dir, id+".json")
	missing := fail("capture_not_found", "expected a local archive page")
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return x, decoded{}, missing
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return x, decoded{}, missing
	}
	if st.Size() > maxFile || st.Size() > *budget {
		return x, decoded{}, fail("budget_exceeded", "pin one archive capture")
	}
	f, err := os.Open(path)
	if err != nil {
		return x, decoded{}, missing
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || int64(len(b)) != st.Size() || snapshot.Hash(b) != id {
		return x, decoded{}, fail("digest_mismatch", "archive capture changed")
	}
	*budget -= st.Size()
	if json.Unmarshal(b, &x) != nil {
		return x, decoded{}, fail("invalid_capture", "invalid archive capture")
	}
	canonical, err := json.Marshal(x)
	if err != nil || !bytes.Equal(b, canonical) {
		return x, decoded{}, fail("invalid_capture", "noncanonical archive capture")
	}
	d, err := decode(x, id)
	return x, d, err
}
