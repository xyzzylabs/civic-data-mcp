package snapshot

import (
	"bytes"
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
	maxManifest     = 64 << 10
	maxArchive      = 128 << 20
	maxIndex        = 96 << 20
	Transform       = "hour-presence/v1"
	LevelTransform  = "hour-extrema/v1"
	EnergyTransform = "hour-laeq/v1"
)

var DigestPattern = regexp.MustCompile("^[0-9a-f]{64}$")

// Adapter owns publisher-specific labels, URL sanitization and parsing.
// Only the CLI can supply a local file. Adapters never fetch from the URL.
type Adapter struct {
	// WholeFile preserves non-monthly editions without assigning a false month.
	WholeFile bool
	Zone      string
	Describe  func(Pin, time.Time) (Manifest, error)
	Read      func(*os.File, *Manifest, time.Time, time.Time) (any, error)
}

func Hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func readFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fileError(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fileError(err)
	}
	if !info.Mode().IsRegular() {
		return nil, fail("unsupported_format", "expected a regular file")
	}
	if info.Size() > limit {
		return nil, fail("budget_exceeded", "file too large")
	}
	// Allocate once for large verified indexes. Refuse concurrent size changes.
	b := make([]byte, info.Size())
	if _, err = io.ReadFull(f, b); err != nil {
		return nil, fileError(err)
	}
	var extra [1]byte
	if _, err = f.Read(extra[:]); err != io.EOF {
		return nil, fail("storage_error", "file changed while reading")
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
	pin, date, err := selectPin(manifest, filepath.Base(archive))
	if err != nil {
		return Snapshot{}, err
	}
	return ImportPinned(root, archive, month, adapter, pin, date)
}

// ImportPinned accepts a reviewed pin from an operator pack. File-based
// imports go through the same staging, verification and replay path.
func ImportPinned(root, archive, month string, adapter Adapter, pin Pin, date string) (Snapshot, error) {
	if _, err := time.Parse(time.DateOnly, date); err != nil || pin.File != filepath.Base(archive) || !DigestPattern.MatchString(pin.SHA256) {
		return Snapshot{}, fail("invalid_manifest", "expected matching archive name, SHA-256 and access date")
	}
	var empty Snapshot
	var start, end time.Time
	if adapter.WholeFile {
		if month != "" {
			return empty, fail("unsupported_edition", "this profile reads the whole source. Omit -month")
		}
	} else {
		var err error
		start, end, err = Month(month, adapter.Zone)
		if err != nil {
			return empty, err
		}
	}
	m, err := adapter.Describe(pin, start)
	if err != nil {
		return empty, err
	}
	m.AccessDate = date
	m.DeclaredMonth = month
	m.Timezone = adapter.Zone
	if m.Transform == "" {
		m.Transform = Transform
		m.IndexSchema = "Elapsed hours from local month start, each with sorted reporting IDs and row counts"
	}
	archiveFile, indexFile := filenames(m)
	if err = os.MkdirAll(root, 0700); err != nil {
		return empty, fileError(err)
	}
	stage, err := os.MkdirTemp(root, ".prepare-")
	if err != nil {
		return empty, fileError(err)
	}
	defer os.RemoveAll(stage)
	f, err := os.OpenFile(filepath.Join(stage, archiveFile), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0400)
	if err != nil {
		return empty, fileError(err)
	}
	m.Bytes, err = verify(archive, f, pin.SHA256)
	var data any
	if err == nil {
		data, err = adapter.Read(f, &m, start, end)
	}
	closeErr := f.Close()
	if err != nil {
		return empty, err
	}
	if closeErr != nil {
		return empty, fileError(closeErr)
	}
	index, err := json.Marshal(data)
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
	for name, body := range map[string][]byte{"manifest.json": b, indexFile: index} {
		if err = os.WriteFile(filepath.Join(stage, name), body, 0400); err != nil {
			return empty, fileError(err)
		}
	}
	// A snapshot becomes visible only after a complete, successful parse.
	if err = os.Rename(stage, filepath.Join(root, s.ID)); err != nil {
		if _, e := os.Lstat(filepath.Join(root, s.ID)); e != nil {
			return empty, fileError(err)
		}
		_, _, err = LoadIndex(root, s.ID)
		if err != nil {
			return empty, err
		}
	}
	return s, nil
}

func filenames(m Manifest) (string, string) {
	if m.Transform == Transform || m.Transform == LevelTransform || m.Transform == EnergyTransform {
		return "archive.zip", "hours.json"
	}
	switch filepath.Ext(m.Input.File) {
	case ".ics":
		return "source.ics", "index.json"
	case ".csv":
		return "source.csv", "index.json"
	case ".json", ".geojson":
		return "source.json", "index.json"
	}
	return "archive.7z", "index.json"
}

func readManifest(root, id string) (Manifest, error) {
	var m Manifest
	if !DigestPattern.MatchString(id) {
		return m, fail("invalid_request", "invalid snapshot ID")
	}
	b, err := readFile(filepath.Join(root, id, "manifest.json"), maxManifest)
	if err != nil {
		return m, err
	}
	if Hash(b) != id || json.Unmarshal(b, &m) != nil {
		return m, fail("digest_mismatch", "invalid snapshot manifest")
	}
	return m, nil
}

// List checks the content-addressed manifests and file presence. A query
// checks both content digests before using any measurements.
func List(root string) ([]Snapshot, error) {
	d, err := os.Open(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fileError(err)
	}
	defer d.Close()
	entries, err := d.ReadDir(4097)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fileError(err)
	}
	if len(entries) > 4096 {
		return nil, fail("budget_exceeded", "too many store entries")
	}
	var results []Snapshot
	for _, entry := range entries {
		if !entry.IsDir() || !DigestPattern.MatchString(entry.Name()) {
			continue
		}
		id := entry.Name()
		candidate, err := Inspect(root, id)
		if err != nil {
			return nil, err
		}
		results = append(results, candidate)
	}
	return results, nil
}

func LoadIndex(root, id string) (Manifest, []byte, error) {
	return loadVerified(root, id, io.Discard)
}

// LoadSource also returns the exact bytes that passed verification. Queries
// never reopen a path between checking a digest and scanning source rows.
func LoadSource(root, id string) (Manifest, []byte, []byte, error) {
	var raw bytes.Buffer
	m, index, err := loadVerified(root, id, &raw)
	if err != nil {
		return m, nil, nil, err
	}
	return m, index, raw.Bytes(), nil
}

func loadVerified(root, id string, dst io.Writer) (Manifest, []byte, error) {
	m, err := readManifest(root, id)
	if err != nil {
		return m, nil, err
	}
	raw, index := filenames(m)
	dir := filepath.Join(root, id)
	if _, err = verify(filepath.Join(dir, raw), dst, m.Input.SHA256); err != nil {
		return m, nil, err
	}
	b, err := readFile(filepath.Join(dir, index), maxIndex)
	if err != nil {
		return m, nil, err
	}
	if Hash(b) != m.IndexSHA256 {
		return m, nil, fail("digest_mismatch", "invalid snapshot index")
	}
	return m, b, nil
}

func Load(root, id string) (Manifest, []Hour, error) {
	m, b, err := LoadIndex(root, id)
	if err != nil {
		return m, nil, err
	}
	return DecodeHours(m, b)
}

func DecodeHours(m Manifest, b []byte) (Manifest, []Hour, error) {
	if m.Transform != Transform && m.Transform != LevelTransform && m.Transform != EnergyTransform {
		return m, nil, fail("unsupported_edition", "expected hourly presence index")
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

// Filenames returns the archived input and derived index names for a manifest.
func Filenames(m Manifest) (string, string) { return filenames(m) }

// Inspect checks one descriptor and its backing files without reading the data.
func Inspect(root, id string) (Snapshot, error) {
	if !DigestPattern.MatchString(id) {
		return Snapshot{}, fail("invalid_request", "invalid snapshot ID")
	}
	dir, err := os.Lstat(filepath.Join(root, id))
	if err != nil || !dir.IsDir() {
		return Snapshot{}, fail("missing_file", "snapshot directory unavailable")
	}
	m, err := readManifest(root, id)
	if err != nil {
		return Snapshot{}, err
	}
	raw, index := filenames(m)
	for _, name := range []string{raw, index} {
		stat, err := os.Lstat(filepath.Join(root, id, name))
		if err != nil {
			return Snapshot{}, fileError(err)
		}
		if !stat.Mode().IsRegular() || (name == raw && stat.Size() != m.Bytes) {
			return Snapshot{}, fail("digest_mismatch", "invalid snapshot backing file")
		}
	}
	return Snapshot{ID: id, Source: m}, nil
}
