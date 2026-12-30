// Package resources reconciles publisher inventories with catalogue copies.
// Only an operator may install an index. A link is never permission to fetch.
package resources

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/payloadcheck"
)

const (
	maxIndex  = 12 << 20
	maxBytes  = 32 << 20
	maxPanels = 32
	maxTable  = 256 << 10
	folder    = "resource-indexes"
)

type Index struct {
	Schema   string    `json:"schema"`
	Catalogs []Catalog `json:"catalogs"`
}
type Catalog struct {
	DocumentSHA string    `json:"document_sha256,omitempty"`
	ID          string    `json:"id"`
	Role        string    `json:"role"`
	AccessDate  string    `json:"access_date"`
	Datasets    []Dataset `json:"datasets"`
}
type Dataset struct {
	ID         string     `json:"id"`
	Identifier string     `json:"identifier"`
	Title      string     `json:"title"`
	Resources  []Resource `json:"resources"`
}
type Resource struct {
	ID       string   `json:"id"`
	URL      string   `json:"url"`
	Kind     string   `json:"kind"`
	Name     string   `json:"name,omitempty"`
	Required []string `json:"required,omitempty"`
	Capture  *Capture `json:"capture,omitempty"`
	Annual   *Annual  `json:"annual,omitempty"`
	Approved string   `json:"approved_request_sha256,omitempty"`
}
type Capture struct {
	SHA        string `json:"sha256"`
	AccessDate string `json:"access_date"`
	Scope      string `json:"scope"`
}
type Annual struct {
	Series   string    `json:"series"`
	Year     string    `json:"year"`
	Group    string    `json:"group"`
	Metric   string    `json:"metric,omitempty"`
	Value    string    `json:"value,omitempty"`
	Measures []Measure `json:"measures"`
}
type Measure struct {
	Name string `json:"name"`
	Unit string `json:"unit"`
}

type entry struct {
	catalog *Catalog
	data    *Dataset
}
type inventory struct {
	index     Index
	id        string
	publisher map[string]entry
	reports   map[*Resource]payloadcheck.Report
	files     map[string][]byte
}

var token = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,159}$")
var hostname = regexp.MustCompile("^([A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?\\.)+[A-Za-z]{2,63}$")

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }
func invalid(msg string) error        { return fail("invalid_request", msg) }
func date(s string) bool              { _, err := time.Parse(time.DateOnly, s); return err == nil }
func label(s string, max int) bool {
	return s != "" && len(s) <= max && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}
func distinct(a []string, n int) bool {
	if len(a) == 0 || len(a) > n {
		return false
	}
	for i, s := range a {
		if !label(s, 128) || slices.Contains(a[:i], s) {
			return false
		}
	}
	return true
}
func requestKey(raw string) string { s, _, _ := strings.Cut(raw, "#"); return snapshot.Hash([]byte(s)) }
func address(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || !strings.HasPrefix(raw, "https://") || len(raw) > 2048 || len(u.Host) > 253 || !hostname.MatchString(u.Host) || u.User != nil || strings.Contains(raw, "\\") || strings.IndexFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return false
	}
	_, err = url.PathUnescape(raw)
	return err == nil
}

func (a *Annual) columns() []string {
	cols := []string{a.Year, a.Group}
	if a.Metric == "" && a.Value == "" {
		for _, m := range a.Measures {
			cols = append(cols, m.Name)
		}
		return cols
	}
	return append(cols, a.Metric, a.Value)
}
func (a *Annual) valid() bool {
	if !token.MatchString(a.Series) || !distinct(a.columns(), 18) {
		return false
	}
	names := []string{}
	for _, m := range a.Measures {
		if !label(m.Unit, 64) {
			return false
		}
		names = append(names, m.Name)
	}
	return distinct(names, 16)
}
func (r Resource) valid(publisher bool) bool {
	if !token.MatchString(r.ID) || !address(r.URL) || (r.Name != "" && !label(r.Name, 256)) || (!geoKind(r.Kind) && !slices.Contains([]string{"csv", "pdf", "zip", "station", "other"}, r.Kind)) {
		return false
	}
	if !publisher && (r.Capture != nil || r.Annual != nil || r.Approved != "" || r.Required != nil) {
		return false
	}
	if r.Required != nil && (r.Kind != "csv" || !distinct(r.Required, 64)) {
		return false
	}
	if r.Annual != nil && (r.Kind != "csv" || !r.Annual.valid()) {
		return false
	}
	// A reviewer binds acquisition to one exact public endpoint. A federated
	// listing cannot supply the approval. Avoid queries and redirects entirely.
	if r.Approved != "" && (r.Annual == nil || r.Approved != requestKey(r.URL) || strings.ContainsAny(r.URL, "?#")) {
		return false
	}
	c := r.Capture
	if geoKind(r.Kind) && c != nil && c.Scope != "sample" {
		return false
	}
	return c == nil || (r.Kind != "other" && date(c.AccessDate) && snapshot.DigestPattern.MatchString(c.SHA) && slices.Contains([]string{"file", "sample", "prefix"}, c.Scope))
}

func containsNull(value any) bool {
	switch a := value.(type) {
	case nil:
		return true
	case []any:
		for _, x := range a {
			if containsNull(x) {
				return true
			}
		}
	case map[string]any:
		for _, x := range a {
			if containsNull(x) {
				return true
			}
		}
	}
	return false
}

func decode(raw []byte) (Index, error) {
	var idx Index
	if len(raw) > maxIndex || !jsoncheck.UniqueJSON(raw) {
		return idx, invalid("expected a bounded unique JSON index")
	}
	schema, err := jsonschema.For[Index](nil)
	if err != nil {
		return idx, err
	}
	checked, err := schema.Resolve(nil)
	if err != nil {
		return idx, err
	}
	var obj any
	if json.Unmarshal(raw, &obj) != nil || containsNull(obj) || checked.Validate(obj) != nil || json.Unmarshal(raw, &idx) != nil {
		return idx, invalid("invalid resource index fields")
	}
	return idx, nil
}

func (v *inventory) validate() error {
	idx := v.index
	if idx.Schema != "resource-index/v1" || len(idx.Catalogs) < 1 || len(idx.Catalogs) > 16 {
		return invalid("expected 1 to 16 resource-index/v1 catalogs")
	}
	ids := map[string]bool{}
	v.publisher = map[string]entry{}
	identities := map[string]bool{}
	nd, nr, nc, np, nz := 0, 0, 0, 0, 0
	for i := range idx.Catalogs {
		c := &idx.Catalogs[i]
		pub := c.Role == "publisher"
		if (c.DocumentSHA != "" && !snapshot.DigestPattern.MatchString(c.DocumentSHA)) || c.Datasets == nil || !token.MatchString(c.ID) || ids[c.ID] || !date(c.AccessDate) || (!pub && c.Role != "national" && c.Role != "regional") {
			return invalid("invalid catalog")
		}
		ids[c.ID] = true
		ds := map[string]bool{}
		for j := range c.Datasets {
			d := &c.Datasets[j]
			nd++
			if d.Resources == nil || nd > 4096 || !token.MatchString(d.ID) || ds[d.ID] || !label(d.Title, 1024) || !label(d.Identifier, 512) {
				return invalid("invalid or duplicate dataset")
			}
			ds[d.ID] = true
			if pub {
				if v.publisher[d.ID].data != nil || identities[d.Identifier] {
					return invalid("ambiguous publisher dataset identity")
				}
				identities[d.Identifier] = true
				v.publisher[d.ID] = entry{c, d}
			}
			resources, links := map[string]bool{}, map[string]bool{}
			for _, r := range d.Resources {
				nr++
				if r.Capture != nil {
					nc++
					if r.Kind == "zip" {
						nz++
					}
				}
				if r.Annual != nil {
					np++
				}
				if nr > 32000 || nz > 4 || nc > 128 || np > maxPanels || !r.valid(pub) || resources[r.ID] || links[r.URL] {
					return invalid("invalid, duplicate or excessive resources")
				}
				resources[r.ID], links[r.URL] = true, true
			}
		}
	}
	if len(v.publisher) == 0 {
		return invalid("at least one publisher dataset is required")
	}
	return nil
}

func read(path string, n int) ([]byte, error) {
	bad := fail("store_error", "expected a bounded regular file")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(n) {
		return nil, bad
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, bad
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(n)+1))
	if err != nil || int64(len(b)) != info.Size() {
		return nil, bad
	}
	return b, nil
}

func (v *inventory) verify(ctx context.Context, dir string) error {
	if err := v.validate(); err != nil {
		return err
	}
	v.reports = map[*Resource]payloadcheck.Report{}
	if v.files == nil {
		v.files = map[string][]byte{}
	}
	budget := maxBytes
	for _, e := range v.publisher {
		for i := range e.data.Resources {
			if err := ctx.Err(); err != nil {
				return err
			}
			r := &e.data.Resources[i]
			c := r.Capture
			if c == nil {
				continue
			}
			raw, ok := v.files[c.SHA]
			if !ok {
				if dir == "" {
					return invalid("supply a directory of pinned files")
				}
				b, err := read(filepath.Join(dir, c.SHA), min(budget, payloadcheck.MaxBytes))
				if err != nil {
					return err
				}
				raw = b
				v.files[c.SHA] = raw
			}
			budget -= len(raw)
			if budget < 0 || (c.Scope == "prefix" && len(raw) > 8192) {
				return fail("budget_exceeded", "resource byte limit exceeded")
			}
			if snapshot.Hash(raw) != c.SHA {
				return fail("digest_mismatch", "resource bytes differ from the pin")
			}
			required := slices.Clone(r.Required)
			if a := r.Annual; a != nil {
				for _, s := range a.columns() {
					if !slices.Contains(required, s) {
						required = append(required, s)
					}
				}
			}
			if geoKind(r.Kind) {
				v.reports[r] = checkGeo(r, raw)
			} else {
				v.reports[r] = payloadcheck.Check(raw, r.Kind, c.Scope != "prefix", required)
			}
		}
	}
	return nil
}
func (v *inventory) save(root string) (string, error) {
	raw, err := json.Marshal(v.index)
	if err != nil || len(raw) > maxIndex {
		return "", invalid("index too large")
	}
	id := snapshot.Hash(raw)
	dir := filepath.Join(root, folder)
	if root == "" || os.MkdirAll(dir, 0700) != nil || !directory(dir) {
		return "", fail("store_error", "cannot open index store")
	}
	tmp, err := os.MkdirTemp(dir, ".install-")
	if err != nil {
		return "", fail("store_error", "cannot stage index")
	}
	defer os.RemoveAll(tmp)
	for sha, b := range v.files {
		if os.WriteFile(filepath.Join(tmp, sha), b, 0600) != nil {
			return "", fail("store_error", "cannot stage resource")
		}
	}
	if os.WriteFile(filepath.Join(tmp, "index.json"), raw, 0600) != nil {
		return "", fail("store_error", "cannot stage index")
	}
	if os.Rename(tmp, filepath.Join(dir, id)) != nil {
		if _, err := load(context.Background(), root, id); err != nil {
			return "", fail("store_error", "cannot verify existing index")
		}
	}
	return id, nil
}

func Install(ctx context.Context, root, manifest, files, authorization string) (string, error) {
	b, err := read(manifest, maxIndex)
	if err != nil {
		return "", err
	}
	idx, err := decode(b)
	if err != nil {
		return "", err
	}
	if authorization != "" && snapshot.Hash(b) != authorization {
		return "", invalid("authorization must pin the exact reviewed manifest")
	}
	for _, c := range idx.Catalogs {
		for _, d := range c.Datasets {
			for _, r := range d.Resources {
				if r.Approved != "" && authorization == "" {
					return "", invalid("approved requests require an explicit operator manifest pin")
				}
			}
		}
	}
	v := inventory{index: idx}
	if err = v.verify(ctx, files); err != nil {
		return "", err
	}
	return v.save(root)
}
func directory(path string) bool { info, err := os.Lstat(path); return err == nil && info.IsDir() }
func load(ctx context.Context, root, id string) (*inventory, error) {
	if !snapshot.DigestPattern.MatchString(id) {
		return nil, invalid("expected a resource index ID")
	}
	dir := filepath.Join(root, folder, id)
	if root == "" || !directory(filepath.Dir(dir)) || !directory(dir) {
		return nil, fail("store_error", "expected resource index directory")
	}
	b, err := read(filepath.Join(dir, "index.json"), maxIndex)
	if err != nil {
		return nil, err
	}
	if snapshot.Hash(b) != id {
		return nil, fail("digest_mismatch", "resource index digest mismatch")
	}
	idx, err := decode(b)
	if err != nil {
		return nil, err
	}
	v := &inventory{index: idx, id: id}
	if err := v.verify(ctx, dir); err != nil {
		return nil, err
	}
	return v, nil
}
