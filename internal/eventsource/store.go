package eventsource

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const version = "event-metadata/v1"
const folder = "event-metadata"
const maxBytes = 512 << 10

// Persist only the extracted metadata. The response digest allows comparison
// against the publisher's page without retaining scripts or embedded media.
type record struct {
	Version string   `json:"version"`
	ID      string   `json:"id"`
	URL     string   `json:"url"`
	Access  string   `json:"retrieved_utc"`
	SHA     string   `json:"html_sha256"`
	Data    Metadata `json:"metadata"`
	Capture string   `json:"-"`
}

func save(root string, v record) (string, error) {
	dir := filepath.Join(root, folder)
	problem := fail("store_error", "cannot install event metadata")
	b, err := json.Marshal(v)
	if err != nil || len(b) > maxBytes {
		return "", fail("budget_exceeded", "event metadata too large")
	}
	id := snapshot.Hash(b)
	if os.MkdirAll(dir, 0700) != nil {
		return "", problem
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return "", problem
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return "", problem
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if closeErr := f.Close(); err != nil || closeErr != nil || os.Chmod(f.Name(), 0400) != nil {
		return "", problem
	}
	dest := filepath.Join(dir, id+".json")
	if err = os.Link(f.Name(), dest); err != nil && !os.IsExist(err) {
		return "", problem
	}
	if _, err := load(dest, id); err != nil {
		return "", err
	}
	return id, nil
}

func load(path, id string) (record, error) {
	bad := fail("digest_mismatch", "invalid saved event metadata")
	var v record
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxBytes {
		return v, bad
	}
	f, err := os.Open(path)
	if err != nil {
		return v, bad
	}
	defer f.Close()
	if s, err := f.Stat(); err != nil || !os.SameFile(st, s) {
		return v, bad
	}
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(b)) != st.Size() || snapshot.Hash(b) != id || json.Unmarshal(b, &v) != nil {
		return v, bad
	}
	enc, err := json.Marshal(v)
	if err != nil || !bytes.Equal(b, enc) || v.Version != version || !snapshot.DigestPattern.MatchString(v.SHA) || v.Data.Title == "" {
		return v, bad
	}
	if _, err = time.Parse(time.RFC3339Nano, v.Access); err != nil {
		return v, bad
	}
	v.Capture = id
	return v, nil
}

func saved(root string, entries []entry) (map[string]record, error) {
	dir := filepath.Join(root, folder)
	out := map[string]record{}
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return out, nil
	}
	bad := fail("store_error", "invalid event metadata directory")
	if err != nil || !st.IsDir() {
		return nil, bad
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, bad
	}
	defer f.Close()
	if s, err := f.Stat(); err != nil || !os.SameFile(st, s) {
		return nil, bad
	}
	names, err := f.Readdirnames(257)
	if err != nil && err != io.EOF {
		return nil, bad
	}
	if len(names) > 256 {
		return nil, fail("budget_exceeded", "use a smaller event store")
	}
	refs := map[string]string{}
	for _, e := range entries {
		if e.canCapture() {
			refs[e.ID] = e.URL
		}
	}
	times := map[string]time.Time{}
	for _, name := range names {
		if strings.HasPrefix(name, ".pending-") {
			continue
		}
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !snapshot.DigestPattern.MatchString(id) {
			return nil, bad
		}
		r, err := load(filepath.Join(dir, name), id)
		if err != nil {
			return nil, err
		}
		if r.URL == "" || refs[r.ID] != r.URL {
			return nil, bad
		}
		when, _ := time.Parse(time.RFC3339Nano, r.Access)
		if when.After(times[r.ID]) || when.Equal(times[r.ID]) && r.Capture > out[r.ID].Capture {
			out[r.ID], times[r.ID] = r, when
		}
	}
	return out, nil
}
