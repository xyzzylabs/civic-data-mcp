package snapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	maxManifest = 64 << 10
	maxArchive  = 128 << 20
	maxIndex    = 32 << 20
	Transform   = "hour-presence/v1"
)

var DigestPattern = regexp.MustCompile("^[0-9a-f]{64}$")

// Adapter owns publisher-specific labels, URL sanitization and parsing.
// Only the CLI can supply a local file. Adapters never fetch from the URL.
type Adapter struct {
	Zone     string
	Describe func(Pin, time.Time) (Manifest, error)
	Read     func(*os.File, *Manifest, time.Time, time.Time) ([]Hour, error)
}

func Hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func readFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fileError(err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fileError(err)
	}
	if int64(len(b)) > limit {
		return nil, fail("budget_exceeded", "file too large")
	}
	return b, nil
}

func fileError(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return fail("missing_file", "required local file is absent")
	}
	return fail("storage_error", "cannot access local file")
}

func selectPin(path, name string) (Pin, string, error) {
	b, err := readFile(path, 2<<20)
	if err != nil {
		return Pin{}, "", err
	}
	var document struct {
		Date   string `json:"access_date"`
		Inputs []Pin  `json:"inputs"`
	}
	if json.Unmarshal(b, &document) != nil {
		return Pin{}, "", fail("invalid_manifest", "cannot decode operator pins")
	}
	if _, err := time.Parse(time.DateOnly, document.Date); err != nil {
		return Pin{}, "", fail("invalid_manifest", "expected access_date YYYY-MM-DD")
	}
	var pin Pin
	for _, p := range document.Inputs {
		if p.File != name {
			continue
		}
		if pin.File != "" {
			return Pin{}, "", fail("ambiguous_edition", "multiple pins for this file")
		}
		pin = p
	}
	if pin.File == "" {
		return Pin{}, "", fail("unsupported_edition", "no matching file in manifest")
	}
	if !DigestPattern.MatchString(pin.SHA256) {
		return Pin{}, "", fail("invalid_manifest", "expected a lowercase SHA-256 pin")
	}
	return pin, document.Date, nil
}

// Verify the exact bytes staged for parsing. The same check runs on every
// read, even when the smaller precomputed index is available.
func verify(src string, dst io.Writer, digest string) (int64, error) {
	f, err := os.Open(src)
	if err != nil {
		return 0, fileError(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return 0, fail("unsupported_format", "expected regular archive file")
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(f, maxArchive+1))
	if err != nil {
		return 0, fileError(err)
	}
	if n > maxArchive {
		return 0, fail("budget_exceeded", "archive too large")
	}
	if hex.EncodeToString(h.Sum(nil)) != digest {
		return 0, fail("digest_mismatch", "archive SHA-256 differs from pin")
	}
	return n, nil
}

func Import(root, manifest, archive, month string, adapter Adapter) (Snapshot, error) {
	var empty Snapshot
	start, end, err := Month(month, adapter.Zone)
	if err != nil {
		return empty, err
	}
	pin, date, err := selectPin(manifest, filepath.Base(archive))
	if err != nil {
		return empty, err
	}
	m, err := adapter.Describe(pin, start)
	if err != nil {
		return empty, err
	}
	m.AccessDate = date
	m.DeclaredMonth = month
	m.Timezone = adapter.Zone
	m.Transform = Transform
	m.IndexSchema = "Elapsed hours from local month start, each with sorted reporting IDs and row counts"
	if err = os.MkdirAll(root, 0700); err != nil {
		return empty, fileError(err)
	}
	stage, err := os.MkdirTemp(root, ".prepare-")
	if err != nil {
		return empty, fileError(err)
	}
	defer os.RemoveAll(stage)
	f, err := os.OpenFile(filepath.Join(stage, "archive.zip"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0400)
	if err != nil {
		return empty, fileError(err)
	}
	m.Bytes, err = verify(archive, f, pin.SHA256)
	var hours []Hour
	if err == nil {
		hours, err = adapter.Read(f, &m, start, end)
	}
	closeErr := f.Close()
	if err != nil {
		return empty, err
	}
	if closeErr != nil {
		return empty, fileError(closeErr)
	}
	index, err := json.Marshal(hours)
	if err != nil || len(index) > maxIndex {
		return empty, fail("budget_exceeded", "index encoding or size limit")
	}
	m.IndexSHA256 = Hash(index)
	b, err := json.Marshal(m)
	if err != nil {
		return empty, fail("invalid_manifest", "manifest encoding failed")
	}
	if len(b) > maxManifest {
		return empty, fail("budget_exceeded", "snapshot manifest too large")
	}
	s := Snapshot{ID: Hash(b), Source: m}
	for name, body := range map[string][]byte{"manifest.json": b, "hours.json": index} {
		if err = os.WriteFile(filepath.Join(stage, name), body, 0400); err != nil {
			return empty, fileError(err)
		}
	}
	// A snapshot becomes visible only after a complete, successful parse.
	if err = os.Rename(stage, filepath.Join(root, s.ID)); err != nil {
		if _, e := os.Lstat(filepath.Join(root, s.ID)); e != nil {
			return empty, fileError(err)
		}
		_, _, err = Load(root, s.ID)
		if err != nil {
			return empty, err
		}
	}
	return s, nil
}

func Load(root, id string) (Manifest, []Hour, error) {
	var m Manifest
	if !DigestPattern.MatchString(id) {
		return m, nil, fail("invalid_request", "invalid snapshot ID")
	}
	dir := filepath.Join(root, id)
	b, err := readFile(filepath.Join(dir, "manifest.json"), maxManifest)
	if err != nil {
		return m, nil, err
	}
	if Hash(b) != id || json.Unmarshal(b, &m) != nil {
		return m, nil, fail("digest_mismatch", "invalid snapshot manifest")
	}
	if m.Transform != Transform {
		return m, nil, fail("unsupported_edition", "unsupported index version")
	}
	if _, err = verify(filepath.Join(dir, "archive.zip"), io.Discard, m.Input.SHA256); err != nil {
		return m, nil, err
	}
	b, err = readFile(filepath.Join(dir, "hours.json"), maxIndex)
	if err != nil {
		return m, nil, err
	}
	if Hash(b) != m.IndexSHA256 {
		return m, nil, fail("digest_mismatch", "invalid hourly index")
	}
	start, end, err := Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return m, nil, err
	}
	var hours []Hour
	if json.Unmarshal(b, &hours) != nil || len(hours) != int(end.Sub(start)/time.Hour) {
		return m, nil, fail("schema_changed", "invalid index or timezone rules changed")
	}
	return m, hours, nil
}
