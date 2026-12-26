// Package cadastre reads municipal INSPIRE Buildings archives published by
// Spain's Dirección General del Catastro. Operator imports and downloads use
// the same parser. Queries never download files or follow links found in GML.
package cadastre

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	maxZip   = 64 << 20
	maxIndex = 512 << 20
	maxPatch = 2 << 20
	schema   = "cadastre-bu/v1"
	note     = "Current cadastral stock only. Dates describe recorded construction, not a reconstruction of past stock. Above-ground floors are counts, not measured heights. Geometry uses the stated projected CRS in metres."
)

func fail(code, msg string) error { return &snapshot.Error{Code: code, Message: msg} }
func invalid(msg string) error    { return fail("invalid_request", msg) }

var (
	bad              = fail("invalid_format", "expected a municipal Catastro INSPIRE Buildings ZIP and matching metadata")
	storage          = fail("storage_error", "cannot access a regular cadastre file in the local store")
	budget           = fail("budget_exceeded", "cadastre data exceeds the supported size")
	mismatch         = fail("digest_mismatch", "cadastre bytes or receipt do not match their SHA-256 pin")
	municipalityName = regexp.MustCompile("^[0-9]{5}-[A-Z0-9ÁÉÍÓÚÀÈÒÜÑÇ][A-Z0-9ÁÉÍÓÚÀÈÒÜÑÇ_ '()-]{0,94}$")
)

type Receipt struct {
	Schema        string         `json:"schema"`
	ID            string         `json:"capture_id,omitempty"`
	Origin        string         `json:"origin"`
	Publisher     string         `json:"publisher"`
	Municipality  string         `json:"municipality"`
	URL           string         `json:"source_url"`
	MaxBytes      int            `json:"max_download_bytes"`
	SHA           string         `json:"sha256,omitempty"`
	Bytes         int            `json:"bytes,omitempty"`
	IndexSHA      string         `json:"index_sha256,omitempty"`
	Access        string         `json:"access_date,omitempty"`
	Edition       string         `json:"metadata_date,omitempty"`
	CRS           string         `json:"crs,omitempty"`
	Buildings     int            `json:"buildings"`
	Parts         int            `json:"building_parts"`
	Patches       int            `json:"polygon_patches"`
	Holes         int            `json:"interior_rings"`
	Unmatched     int            `json:"parts_without_parent"`
	ZeroFloors    int            `json:"parts_zero_floors"`
	UnknownFloors int            `json:"parts_unknown_floors"`
	YearCounts    map[string]int `json:"buildings_single_date_by_year,omitempty"`
	Intervals     int            `json:"buildings_date_intervals"`
	UnknownDates  int            `json:"buildings_unknown_or_invalid_date"`
	Note          string         `json:"note"`
}

func (r Receipt) key() string {
	r.ID = ""
	encoded, _ := json.Marshal(r)
	return snapshot.Hash(encoded)
}
func plan(name string) (Receipt, error) {
	if strings.EqualFold(name, "Barcelona") || name == "08900" {
		name = "08900-BARCELONA"
	}
	if !municipalityName.MatchString(name) || strings.TrimSpace(name) != name {
		return Receipt{}, invalid("expected Barcelona or a Catastro municipality token such as 08900-BARCELONA")
	}
	u := "https://www.catastro.hacienda.gob.es/INSPIRE/Buildings/" + name[:2] + "/" + url.PathEscape(name) + "/A.ES.SDGC.BU." + name[:5] + ".zip"
	return Receipt{Schema: schema, Origin: "dry_run", Municipality: name, URL: u, Publisher: "Dirección General del Catastro", MaxBytes: maxZip, Note: note}, nil
}

type pin struct {
	Municipality string `json:"municipality"`
	SHA          string `json:"sha256"`
	Access       string `json:"access_date"`
}

func Import(ctx context.Context, root, path string, in io.Reader) (Receipt, error) {
	var q pin
	raw, err := io.ReadAll(io.LimitReader(in, 4097))
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err != nil || len(raw) > 4096 || !jsoncheck.UniqueJSON(raw) || dec.Decode(&q) != nil || !snapshot.DigestPattern.MatchString(q.SHA) {
		return Receipt{}, invalid("expected municipality, access_date and sha256")
	}
	if day, err := time.Parse(time.DateOnly, q.Access); err != nil || day.Year() == 0 {
		return Receipt{}, invalid("expected an ISO access date")
	}
	r, err := plan(q.Municipality)
	if err != nil {
		return Receipt{}, err
	}
	b, err := readBytes(path, maxZip)
	if err != nil {
		return Receipt{}, err
	}
	r.Origin, r.Access = "local_import", q.Access
	return save(ctx, root, r, b, q.SHA)
}

type CaptureRequest struct {
	Municipality string `json:"municipality" jsonschema:"Barcelona or the exact Catastro municipality token, such as 08900-BARCELONA. This is not an INE code."`
	SHA          string `json:"sha256,omitempty"`
	DryRun       bool   `json:"dry_run,omitempty" jsonschema:"Show the source and 64 MiB ceiling without reading the store or network."`
	Refresh      bool   `json:"refresh,omitempty" jsonschema:"Bypass local lookup and request the published ZIP again."`
}

func Capture(ctx context.Context, root string, q CaptureRequest) (Receipt, error) {
	return capture(ctx, root, q, publichttp.ReadPortal)
}

func capture(ctx context.Context, root string, q CaptureRequest, fetch func(context.Context, string, int64) ([]byte, error)) (Receipt, error) {
	r, err := plan(q.Municipality)
	if err != nil {
		return Receipt{}, err
	}
	if q.SHA != "" && !snapshot.DigestPattern.MatchString(q.SHA) {
		return Receipt{}, invalid("expected a SHA-256 digest")
	}
	if q.DryRun {
		return r, nil
	}
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if !q.Refresh {
		found, err := lookup(ctx, root, r.Municipality, q.SHA)
		if err != nil || found.ID != "" {
			return found, err
		}
	}
	raw, err := fetch(ctx, r.URL, maxZip)
	if err != nil {
		if _, moved := err.(*publichttp.PortalLocation); moved {
			return Receipt{}, fail("fetch_failed", "cadastre redirects are disabled")
		}
		return Receipt{}, err
	}
	r.Access, r.Origin = time.Now().UTC().Format(time.DateOnly), "publisher"
	return save(ctx, root, r, raw, q.SHA)
}

func realDir(dir string) bool {
	st, err := os.Lstat(dir)
	return err == nil && st.IsDir()
}
func openFile(path string, limit int64) (*os.File, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, storage
	}
	if st.Size() > limit {
		return nil, budget
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, storage
	}
	if v, err := f.Stat(); err != nil || !os.SameFile(st, v) {
		f.Close()
		return nil, storage
	}
	return f, nil
}
func readBytes(path string, limit int64) ([]byte, error) {
	f, err := openFile(path, limit)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, storage
	}
	return b, nil
}
func save(ctx context.Context, root string, r Receipt, raw []byte, pin string) (Receipt, error) {
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if len(raw) > maxZip {
		return Receipt{}, budget
	}
	r.SHA, r.Bytes = snapshot.Hash(raw), len(raw)
	if pin != "" && r.SHA != pin {
		return Receipt{}, mismatch
	}
	dir := filepath.Join(root, "cadastre")
	if os.MkdirAll(dir, 0700) != nil || !realDir(dir) {
		return Receipt{}, storage
	}
	tmp, err := os.MkdirTemp(dir, ".index-")
	if err != nil {
		return Receipt{}, storage
	}
	defer os.RemoveAll(tmp)
	f, err := os.OpenFile(filepath.Join(tmp, "patches.ndjson"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return Receipt{}, storage
	}
	hash := sha256.New()
	err = index(ctx, raw, &r, io.MultiWriter(f, hash))
	closeErr := f.Close()
	if err != nil {
		return Receipt{}, err
	}
	if closeErr != nil {
		return Receipt{}, storage
	}
	r.IndexSHA = hex.EncodeToString(hash.Sum(nil))
	r.ID = r.key()
	b, _ := json.Marshal(r)
	if len(b) > 128<<10 {
		return Receipt{}, budget
	}
	if os.WriteFile(filepath.Join(tmp, "source.zip"), raw, 0600) != nil || os.WriteFile(filepath.Join(tmp, "receipt.json"), b, 0600) != nil {
		return Receipt{}, storage
	}
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if os.Rename(tmp, filepath.Join(dir, r.ID)) != nil {
		return verified(ctx, root, r.ID, nil)
	}
	return r, nil
}
func manifest(dir, id string) (Receipt, error) {
	if !snapshot.DigestPattern.MatchString(id) {
		return Receipt{}, invalid("invalid capture_id")
	}
	folder := filepath.Join(dir, id)
	if !realDir(dir) || !realDir(folder) {
		return Receipt{}, storage
	}
	b, err := readBytes(filepath.Join(folder, "receipt.json"), 128<<10)
	if err != nil {
		return Receipt{}, err
	}
	var r Receipt
	if !jsoncheck.UniqueJSON(b) || json.Unmarshal(b, &r) != nil || r.ID != id || r.Schema != schema || r.key() != id {
		return Receipt{}, mismatch
	}
	canonical, _ := json.Marshal(r)
	if !bytes.Equal(canonical, b) {
		return Receipt{}, mismatch
	}
	p, err := plan(r.Municipality)
	if err != nil || p.URL != r.URL {
		return Receipt{}, mismatch
	}
	return r, nil
}

func verified(ctx context.Context, root, id string, scan func(io.Reader) error) (Receipt, error) {
	dir := filepath.Join(root, "cadastre")
	r, err := manifest(dir, id)
	if err != nil {
		return Receipt{}, err
	}
	for _, entry := range []struct {
		name, sha string
		size      int64
	}{
		{"source.zip", r.SHA, maxZip}, {"patches.ndjson", r.IndexSHA, maxIndex},
	} {
		if err := ctx.Err(); err != nil {
			return Receipt{}, err
		}
		f, err := openFile(filepath.Join(dir, id, entry.name), entry.size)
		if err != nil {
			return Receipt{}, err
		}
		h := sha256.New()
		reader := io.TeeReader(io.LimitReader(f, entry.size+1), h)
		if scan != nil && entry.name == "patches.ndjson" {
			err = scan(reader)
		} else {
			_, err = io.Copy(io.Discard, reader)
		}
		f.Close()
		if err != nil {
			if ctx.Err() != nil {
				return Receipt{}, ctx.Err()
			}
			return Receipt{}, mismatch
		}
		if hex.EncodeToString(h.Sum(nil)) != entry.sha {
			return Receipt{}, mismatch
		}
	}
	return r, nil
}
func lookup(ctx context.Context, root, municipality, sha string) (Receipt, error) {
	dir := filepath.Join(root, "cadastre")
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return Receipt{}, nil
	}
	if !realDir(dir) {
		return Receipt{}, storage
	}
	d, err := os.Open(dir)
	if err != nil {
		return Receipt{}, storage
	}
	defer d.Close()
	names, err := d.Readdirnames(257)
	if (err != nil && err != io.EOF) || len(names) > 256 {
		return Receipt{}, budget
	}
	id := ""
	for _, name := range names {
		if !snapshot.DigestPattern.MatchString(name) {
			continue
		}
		r, err := manifest(dir, name)
		if err != nil {
			return Receipt{}, err
		}
		if r.Municipality == municipality && (sha == "" || sha == r.SHA) {
			if id != "" {
				return Receipt{}, invalid("several captures match, use read_cadastre by capture_id or request a refresh")
			}
			id = name
		}
	}
	if id == "" {
		return Receipt{}, nil
	}
	return verified(ctx, root, id, nil)
}
