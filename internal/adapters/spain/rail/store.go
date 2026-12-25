// Package rail links immutable GTFS schedules to verified GTFS Realtime captures.
package rail

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type Source struct {
	Key       string `json:"source"`
	Portal    string `json:"portal"`
	DatasetID string `json:"dataset_id"`
	URL       string `json:"url"`
	Service   string `json:"service"`
}

// URLs are operator-reviewed. Only the source key crosses the tool boundary.
var registry = []Source{
	{"fgc", "fgc", "gtfs_zip", "https://www.fgc.cat/google/google_transit.zip", "FGC"},
	{"renfe_cercanias", "renfe", "77525d66-f095-46d0-80c0-37f735d4342f", "https://ssl.renfe.com/ftransit/Fichero_CER_FOMENTO/fomento_transit.zip", "Cercanías"},
	{"renfe_ld", "renfe", "34be0058-3a3d-4ee1-89cd-512e1226f53f", "https://ssl.renfe.com/gtransit/Fichero_AV_LD/google_transit.zip", "AV/LD/MD"},
}

const (
	archives     = "gtfs-archives"
	editions     = "gtfs-schedules"
	observations = "gtfs-history"
	maxArchive   = 64 << 20
)

func problem(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }
func invalid(detail string) error       { return problem("invalid_request", detail) }
func mismatch() error {
	return problem("digest_mismatch", "GTFS receipt or archived bytes differ from their digest")
}
func diskErr() error { return problem("store_error", "cannot access the private railway store") }
func source(key string) (Source, bool) {
	for _, s := range registry {
		if s.Key == key {
			return s, true
		}
	}
	return Source{}, false
}

type PrepareRequest struct {
	Source string `json:"source"`
	SHA256 string `json:"sha256,omitempty" jsonschema:"Optional required archive digest."`
}
type Edition struct {
	ID        string `json:"schedule_id,omitempty"`
	Source    Source `json:"publisher"`
	SHA256    string `json:"sha256"`
	Bytes     int    `json:"bytes"`
	FetchedAt string `json:"fetched_at"`
	Timezone  string `json:"timezone"`
	First     string `json:"calendar_start"`
	Last      string `json:"calendar_end"`
	Trips     int    `json:"trips"`
	Stops     int    `json:"stops"`
	Routes    int    `json:"routes"`
	StopTimes int    `json:"stop_times"`
	Missing   int    `json:"trips_without_stop_times"`
}
type Directory struct {
	Sources  []Source  `json:"sources"`
	Editions []Edition `json:"schedules"`
	Note     string    `json:"note"`
}

func read(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, problem("source_not_found", "local GTFS file unavailable")
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, mismatch()
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, diskErr()
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, mismatch()
	}
	return b, nil
}
func verified(root, kind, id, ext string, limit int64) ([]byte, error) {
	if !snapshot.DigestPattern.MatchString(id) {
		return nil, invalid("expected a SHA-256 ID")
	}
	dir := filepath.Join(root, kind)
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return nil, problem("source_not_found", "missing local GTFS directory")
	}
	b, err := read(filepath.Join(dir, id+ext), limit)
	if err != nil {
		return nil, err
	}
	if snapshot.Hash(b) != id {
		return nil, mismatch()
	}
	return b, nil
}
func put(root, kind, ext string, b []byte) (string, error) {
	id := snapshot.Hash(b)
	dir := filepath.Join(root, kind)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", diskErr()
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return "", diskErr()
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return "", diskErr()
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil || os.Chmod(f.Name(), 0400) != nil {
		return "", diskErr()
	}
	if err := os.Link(f.Name(), filepath.Join(dir, id+ext)); err != nil {
		if !os.IsExist(err) {
			return "", diskErr()
		}
		if _, err := verified(root, kind, id, ext, int64(len(b))); err != nil {
			return "", err
		}
	}
	return id, nil
}

func ids(root, kind string, limit int) ([]string, error) {
	dir := filepath.Join(root, kind)
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !st.IsDir() {
		return nil, diskErr()
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, diskErr()
	}
	defer f.Close()
	names, err := f.Readdirnames(limit + 1)
	if err != nil && err != io.EOF {
		return nil, diskErr()
	}
	if len(names) > limit {
		return nil, problem("budget_exceeded", "railway collection is full. Select a smaller store")
	}
	var out []string
	for _, n := range names {
		if strings.HasPrefix(n, ".pending-") {
			continue
		}
		id, ok := strings.CutSuffix(n, ".json")
		if !ok || !snapshot.DigestPattern.MatchString(id) {
			return nil, mismatch()
		}
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}
func describe(root, id string) (Edition, error) {
	b, err := verified(root, editions, id, ".json", 4096)
	if err != nil {
		return Edition{}, err
	}
	var e Edition
	if json.Unmarshal(b, &e) != nil || e.ID != "" || !snapshot.DigestPattern.MatchString(e.SHA256) {
		return Edition{}, mismatch()
	}
	if s, ok := source(e.Source.Key); !ok || s != e.Source {
		return Edition{}, mismatch()
	}
	if _, err := time.Parse(time.RFC3339, e.FetchedAt); err != nil {
		return Edition{}, mismatch()
	}
	e.ID = id
	return e, nil
}
func List(root string, _ struct{}) (Directory, error) {
	d := Directory{registry, []Edition{}, "prepare_gtfs downloads a schedule online. Read a verified local edition with read_gtfs_schedule or match_gtfs_rt. Calendar bounds can contain gaps."}
	all, err := ids(root, editions, 512)
	if err != nil {
		return Directory{}, err
	}
	for _, id := range all {
		e, err := describe(root, id)
		if err != nil {
			return Directory{}, err
		}
		d.Editions = append(d.Editions, e)
	}
	sort.SliceStable(d.Editions, func(i, j int) bool { return d.Editions[i].FetchedAt > d.Editions[j].FetchedAt })
	return d, nil
}

// Recheck raw bytes on every read. Keep at most one parsed schedule per
// publisher service and serialize large decodes across concurrent MCP calls.
var cache struct {
	sync.Mutex
	bySource map[string]cached
}

type cached struct {
	digest   string
	schedule *Schedule
}

func parsed(ctx context.Context, key, digest string, b []byte) (*Schedule, error) {
	cache.Lock()
	defer cache.Unlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if c, ok := cache.bySource[key]; ok && c.digest == digest {
		return c.schedule, nil
	}
	s, err := parseSchedule(ctx, b)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, problem("schema_changed", "invalid or unsupported GTFS schedule")
	}
	if cache.bySource == nil {
		cache.bySource = make(map[string]cached)
	}
	cache.bySource[key] = cached{digest, s}
	return s, nil
}
func edition(src Source, s *Schedule, sha, when string, n int) Edition {
	return Edition{Source: src, SHA256: sha, Bytes: n, FetchedAt: when, Timezone: s.Timezone, First: s.StartDate, Last: s.EndDate, Trips: len(s.Trips), Stops: len(s.Stops), Routes: len(s.Routes), StopTimes: s.StopTimes, Missing: s.TripsWithoutTimes}
}
func load(ctx context.Context, root, id string) (Edition, *Schedule, error) {
	e, err := describe(root, id)
	if err != nil {
		return Edition{}, nil, err
	}
	b, err := verified(root, archives, e.SHA256, ".zip", maxArchive)
	if err != nil {
		return Edition{}, nil, err
	}
	s, err := parsed(ctx, e.Source.Key, e.SHA256, b)
	if err != nil {
		return Edition{}, nil, err
	}
	want := edition(e.Source, s, e.SHA256, e.FetchedAt, len(b))
	want.ID = id
	if e != want {
		return Edition{}, nil, mismatch()
	}
	return e, s, nil
}
func install(ctx context.Context, root string, q PrepareRequest, when string, b []byte) (Edition, error) {
	src, ok := source(q.Source)
	if !ok {
		return Edition{}, invalid("unknown GTFS schedule")
	}
	if _, err := time.Parse(time.RFC3339, when); err != nil || !strings.HasSuffix(when, "Z") {
		return Edition{}, invalid("expected a UTC retrieval timestamp")
	}
	sha := snapshot.Hash(b)
	if q.SHA256 != "" && q.SHA256 != sha {
		return Edition{}, mismatch()
	}
	s, err := parsed(ctx, src.Key, sha, b)
	if err != nil {
		return Edition{}, err
	}
	e := edition(src, s, sha, when, len(b))
	if _, err = put(root, archives, ".zip", b); err != nil {
		return Edition{}, err
	}
	data, _ := json.Marshal(e)
	e.ID, err = put(root, editions, ".json", data)
	return e, err
}
func Prepare(ctx context.Context, root string, q PrepareRequest) (Edition, error) {
	src, ok := source(q.Source)
	if !ok || q.SHA256 != "" && !snapshot.DigestPattern.MatchString(q.SHA256) {
		return Edition{}, invalid("unknown GTFS source or invalid digest")
	}
	b, err := publichttp.ReadPortal(ctx, src.URL, maxArchive)
	if err != nil {
		var moved *publichttp.PortalLocation
		if errors.As(err, &moved) {
			return Edition{}, problem("unsupported_endpoint", "unexpected schedule redirect")
		}
		return Edition{}, err
	}
	return install(ctx, root, q, time.Now().UTC().Format(time.RFC3339), b)
}

// Import is CLI only. It accepts a previously verified operator download.
func Import(root, path string, in io.Reader) (Edition, error) {
	var q struct {
		Source    string `json:"source"`
		SHA256    string `json:"sha256"`
		FetchedAt string `json:"fetched_at"`
	}
	raw, err := io.ReadAll(io.LimitReader(in, 4097))
	if err != nil || len(raw) > 4096 || json.Unmarshal(raw, &q) != nil || !snapshot.DigestPattern.MatchString(q.SHA256) {
		return Edition{}, invalid("expected source, sha256 and fetched_at")
	}
	b, err := read(path, maxArchive)
	if err != nil {
		return Edition{}, err
	}
	return install(context.Background(), root, PrepareRequest{q.Source, q.SHA256}, q.FetchedAt, b)
}
