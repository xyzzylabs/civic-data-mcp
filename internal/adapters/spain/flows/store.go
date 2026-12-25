// Package flows reads the Ministry's daily basic district trip matrices.
// Only the operator can supply files or fetch one reviewed prefix or day.
package flows

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const (
	base        = "https://movilidad-opendata.mitma.es/"
	license     = base + "LICENCIA%20de%20datos%20abiertos%20del%20MITMA%2020201203.pdf"
	method      = "https://cdn.transportes.gob.es/portal-web-transportes/ministerio/bigdata/a3_informe_metodologico_resumen_v3.pdf"
	transform   = "mitms-basic-internal-od/v1"
	maxPrefix   = 8 << 20
	maxTripFile = 320 << 20
)

type Artifact struct {
	URL         string `json:"url"`
	Modified    string `json:"modified"`
	ETag        string `json:"etag"`
	ObjectBytes int64  `json:"object_bytes"`
	Bytes       int64  `json:"bytes"`
	SHA256      string `json:"sha256"`
}

type Manifest struct {
	Synthetic    bool     `json:"synthetic,omitempty"`
	Date         string   `json:"date"`
	AccessDate   string   `json:"access_date"`
	Municipality string   `json:"municipality_ine"`
	Trips        Artifact `json:"trips"`
	Crosswalk    Artifact `json:"crosswalk"`
	Names        Artifact `json:"names"`
	Discarded    Artifact `json:"discarded"`
}

type input struct {
	name, key string
	pin       Artifact
	max       int64
}

func (m Manifest) partial() bool { return m.Trips.Bytes < m.Trips.ObjectBytes }
func (m Manifest) files() []input {
	day := m.day()
	name := "trips.csv.gz"
	if m.partial() {
		name += ".prefix"
	}
	return []input{
		{name, "estudios_basicos/por-distritos/viajes/ficheros-diarios/" + m.Date[:7] + "/" + day + "_Viajes_distritos.csv.gz", m.Trips, maxTripFile},
		{"crosswalk.csv", "zonificacion/relacion_ine_zonificacionMitma.csv", m.Crosswalk, 4 << 20},
		{"names.csv", "zonificacion/zonificacion_distritos/nombres_distritos.csv", m.Names, 1 << 20},
		{"discarded.csv", "estudios_basicos/calidad/ficheros-diarios/" + m.Date[:7] + "/" + day + "_distritos_descartados.csv", m.Discarded, 128 << 10},
	}
}
func (m Manifest) day() string { return m.Date[:4] + m.Date[5:7] + m.Date[8:] }

var (
	municipality = regexp.MustCompile(`^[0-9]{5}$`)
	etag         = regexp.MustCompile(`^[0-9a-f]{32}(-[0-9]{1,6})?$`)
)

func (m Manifest) validate() error {
	_, err := time.Parse(time.DateOnly, m.Date)
	access, e := time.Parse(time.DateOnly, m.AccessDate)
	if err != nil || e != nil || m.Date < "2022-01-01" || m.Date > "2025-06-30" || m.AccessDate < m.Date || !municipality.MatchString(m.Municipality) {
		return errors.New("expected INE municipality and basic study date between 2022-01-01 and 2025-06-30 with access date")
	}
	for i, f := range m.files() {
		p := f.pin
		mod, e := time.Parse(time.RFC3339, p.Modified)
		if e != nil || !mod.Before(access.AddDate(0, 0, 1)) || p.URL != base+f.key || !etag.MatchString(p.ETag) || !snapshot.DigestPattern.MatchString(p.SHA256) || p.Bytes < 1 || p.Bytes > p.ObjectBytes || p.ObjectBytes > f.max || (p.Bytes != p.ObjectBytes && (i != 0 || p.Bytes > maxPrefix)) {
			return fmt.Errorf("invalid release pin or size for %s", f.name)
		}
	}
	return nil
}

func readLimited(r io.Reader, n int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, n+1))
	if err != nil || int64(len(b)) > n {
		return nil, errors.New("cannot read bounded input")
	}
	return b, nil
}

func parseManifest(path string) (Manifest, error) {
	f, err := os.Open(path)
	if err != nil {
		return Manifest{}, err
	}
	defer f.Close()
	b, err := readLimited(f, 16<<10)
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if !tabular.UniqueJSON(b) || dec.Decode(&m) != nil {
		return Manifest{}, errors.New("expected one flow manifest")
	}
	return m, m.validate()
}

func (p Artifact) byteRange() string { return fmt.Sprintf("bytes 0-%d/%d", p.Bytes-1, p.ObjectBytes) }

func fetch(ctx context.Context, p Artifact) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("If-Match", `"`+p.ETag+`"`)
	code := http.StatusOK
	contentRange := ""
	if p.Bytes < p.ObjectBytes {
		req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", p.Bytes-1))
		contentRange = p.byteRange()
		code = http.StatusPartialContent
	}
	timeout := 45 * time.Second
	if p.Bytes > maxPrefix {
		timeout = 5 * time.Minute
	}
	client := http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	modified, _ := time.Parse(time.RFC3339, p.Modified)
	if res.StatusCode != code || res.ContentLength != p.Bytes || res.Header.Get("Content-Range") != contentRange || res.Header.Get("ETag") != req.Header.Get("If-Match") || res.Header.Get("Last-Modified") != modified.UTC().Format(http.TimeFormat) {
		res.Body.Close()
		return nil, errors.New("unexpected MITMS object, length, revision or byte range")
	}
	return res.Body, nil
}

func verify(ctx context.Context, r io.Reader, w io.Writer, p Artifact) error {
	h := sha256.New()
	dst := io.MultiWriter(h, w)
	buf := make([]byte, 128<<10)
	src := &io.LimitedReader{R: r, N: p.Bytes + 1}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, e := src.Read(buf)
		if n > 0 {
			if _, err := dst.Write(buf[:n]); err != nil {
				return err
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
	}
	if src.N != 1 || hex.EncodeToString(h.Sum(nil)) != p.SHA256 {
		return &snapshot.Error{Code: "digest_mismatch", Message: "flow input length or SHA-256 mismatch"}
	}
	return nil
}

func stage(ctx context.Context, dst, dir string, f input) error {
	var src io.ReadCloser
	var err error
	if dir == "" {
		src, err = fetch(ctx, f.pin)
	} else {
		src, err = os.Open(filepath.Join(dir, f.name))
	}
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.OpenFile(filepath.Join(dst, f.name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = verify(ctx, src, out, f.pin)
	if e := out.Close(); err == nil {
		err = e
	}
	return err
}

// Import verifies all source bytes before decoding any rows. An empty dir
// selects the explicit operator-only prefix download mode.
func Import(ctx context.Context, root, manifest, dir string) (Result, error) {
	m, err := parseManifest(manifest)
	if err != nil {
		return Result{}, err
	}
	if root == "" || dir == "" && (!m.partial() || m.Synthetic) {
		return Result{}, errors.New("specify a store and use -dir for local files or a matching fetch mode")
	}
	return install(ctx, root, dir, m)
}

// FetchDay is an explicit opt-in to a single complete, size- and digest-pinned
// district release. Import with an empty directory never enables this mode.
func FetchDay(ctx context.Context, root, manifest string) (Result, error) {
	m, err := parseManifest(manifest)
	if err != nil {
		return Result{}, err
	}
	if root == "" || m.partial() || m.Synthetic {
		return Result{}, errors.New("-fetch-day requires a store and a complete non-synthetic daily manifest")
	}
	return install(ctx, root, "", m)
}

func install(ctx context.Context, root, dir string, m Manifest) (Result, error) {
	parent := filepath.Join(root, "flows")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return Result{}, err
	}
	tmp, err := os.MkdirTemp(parent, ".import-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(tmp)
	files := m.files()
	fullFetch := dir == "" && !m.partial()
	if fullFetch {
		// Check the small daily exclusions first, then both geography files.
		slices.Reverse(files)
	}
	for i, f := range files {
		if fullFetch && i == len(files)-1 {
			// A valid digest alone cannot establish compatible zone definitions.
			check := index{Inputs: m}
			if err := check.geography(tmp); err != nil {
				return Result{}, err
			}
		}
		if err = stage(ctx, tmp, dir, f); err != nil {
			return Result{}, fmt.Errorf("%s: %w", f.name, err)
		}
	}
	idx, err := build(ctx, tmp, m)
	if err != nil {
		return Result{}, err
	}
	b, err := json.Marshal(idx)
	if err != nil {
		return Result{}, err
	}
	id := snapshot.Hash(b)
	if err = os.WriteFile(filepath.Join(tmp, "index.json"), b, 0600); err != nil {
		return Result{}, err
	}
	dest := filepath.Join(parent, id)
	if err = os.Rename(tmp, dest); err != nil {
		if _, e := os.Stat(dest); e != nil {
			return Result{}, err
		}
	}
	return Read(ctx, root, Request{SnapshotID: id, Limit: 1})
}

func load(ctx context.Context, root, id string) (index, error) { return inspect(ctx, root, id, true) }

func inspect(ctx context.Context, root, id string, verifyBytes bool) (index, error) {
	if !snapshot.DigestPattern.MatchString(id) {
		return index{}, bad("invalid snapshot_id")
	}
	store, err := os.OpenRoot(filepath.Join(root, "flows"))
	if err != nil {
		return index{}, bad("flow store unavailable")
	}
	defer store.Close()
	f, err := store.Open(filepath.Join(id, "index.json"))
	if err != nil {
		return index{}, bad("flow snapshot unavailable")
	}
	b, err := readLimited(f, 8<<20)
	f.Close()
	var idx index
	if err != nil || snapshot.Hash(b) != id || json.Unmarshal(b, &idx) != nil || idx.Transform != transform || idx.Inputs.validate() != nil {
		return index{}, &snapshot.Error{Code: "digest_mismatch", Message: "invalid or modified flow index"}
	}
	for _, part := range idx.Inputs.files() {
		path := filepath.Join(id, part.name)
		stat, e := store.Lstat(path)
		if e != nil || !stat.Mode().IsRegular() {
			return index{}, bad("required flow input missing")
		}
		if !verifyBytes {
			if stat.Size() != part.pin.Bytes {
				return index{}, &snapshot.Error{Code: "digest_mismatch", Message: "flow size differs from the manifest"}
			}
			continue
		}
		src, e := store.Open(path)
		if e != nil {
			return index{}, bad("required flow input missing")
		}
		e = verify(ctx, src, io.Discard, part.pin)
		src.Close()
		if e != nil {
			return index{}, e
		}
	}
	return idx, nil
}
