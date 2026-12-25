// Package replay transports a single offline query, its expected answer
// and its exact, independently verifiable source dependencies.
package replay

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/flows"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const (
	format      = "civic-query-replay/v1"
	maxTotal    = 1 << 30
	maxFile     = 192 << 20
	maxFiles    = 9000
	maxManifest = 4 << 20
	maxResult   = 8 << 20
)

type Summary struct {
	Format         string `json:"format"`
	Version        string `json:"version"`
	Tool           string `json:"tool"`
	RequestSHA256  string `json:"request_sha256"`
	ResponseSHA256 string `json:"response_sha256"`
	Dependencies   int    `json:"dependencies"`
	ArchiveSHA256  string `json:"archive_sha256,omitempty"`
}
type manifest struct {
	Summary
	Files []file `json:"files"`
}

func invalid(msg string) error { return &snapshot.Error{Code: "invalid_bundle", Message: msg} }

// Only complete MITMS trips may exceed the normal per-file cap.
func fileLimit(path string) int64 {
	p := strings.Split(path, "/")
	if len(p) == 3 && p[0] == "flows" && snapshot.DigestPattern.MatchString(p[1]) && p[2] == "trips.csv.gz" {
		return flows.MaxTripBytes
	}
	return maxFile
}

func validPath(path string) bool {
	p := strings.Split(path, "/")
	if len(p) == 3 {
		if !snapshot.DigestPattern.MatchString(p[1]) {
			return false
		}
		switch p[0] {
		case "portal-tables":
			return p[2] == "pin.json" || p[2] == "source"
		case "traffic", "gauges":
			return p[2] == "manifest.json" || p[2] == "index.json" || p[2] == "source.csv" || (p[0] == "traffic" && p[2] == "source.json")
		case "flows":
			switch p[2] {
			case "index.json", "crosswalk.csv", "names.csv", "discarded.csv", "trips.csv.gz", "trips.csv.gz.prefix":
				return true
			}
		}
		return false
	}
	if len(p) != 2 {
		return false
	}
	if snapshot.DigestPattern.MatchString(p[0]) {
		switch p[1] {
		case "manifest.json", "archive.zip", "hours.json", "archive.7z", "index.json", "source.csv", "source.json", "source.ics":
			return true
		}
		return false
	}
	ext := ".json"
	switch p[0] {
	case "gtfs-archives":
		ext = ".zip"
	case "gtfs-schedules", "gtfs-history", "rail-bikes", "portal-pages", "portal-samples", "portal-histories", "portal-history-bodies":
	default:
		return false
	}
	id, ok := strings.CutSuffix(p[1], ext)
	return ok && snapshot.DigestPattern.MatchString(id)
}

// Fixed allowlist. Reject discovery, network, dynamic pack or arbitrary
// destination requests even if additional tools become available later.
func run(root, layers, tool string, b []byte) (any, error) {
	if len(b) > service.MaxRequest || !tabular.UniqueJSON(b) {
		return nil, invalid("expected one bounded JSON request with distinct keys")
	}
	switch tool {
	case "export_join":
		// Recreate every match to verify the complete NDJSON digest. The
		// private ZIP needs only its summary and original source inputs.
		dir, err := os.MkdirTemp("", ".replay-join-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		return service.ExportJoin(root, filepath.Join(dir, "matches.ndjson"), b)
	case "read_mobility_flows", "read_mobility_gauges", "read_traffic",
		"join_portals", "profile_portal", "plan_portal_join", "get_portal_history", "plan_idescat_join", "read_idescat", "replay_portal",
		"join_gtfs_context", "match_gtfs_rt", "gtfs_route_reliability", "get_gtfs_history", "read_gtfs_schedule", "read_gtfs_rt",
		"join_sources", "query_spatial", "compare_periods", "get_station_history", "diff_versions", "get_coverage", "get_weather_coverage", "query_data", "describe_dataset", "get_geojson":
		tools := service.Tools
		if tool == "join_gtfs_context" && layers != "" {
			var err error
			tools, err = service.ConfiguredWithContext("", false, layers)
			if err != nil {
				return nil, err
			}
		}
		for _, t := range tools {
			if t.Name == tool {
				return t.Run(root, b)
			}
		}
	}
	return nil, invalid("unsupported replay tool")
}

func evaluate(root, layers, tool string, request []byte) (manifest, []byte, error) {
	value, err := run(root, layers, tool, request)
	if err != nil {
		return manifest{}, nil, err
	}
	result, err := json.Marshal(value)
	if err != nil || len(result) > maxResult {
		return manifest{}, nil, invalid("result exceeds replay budget")
	}
	files, err := dependencies(root, layers, tool, request, value)
	if err != nil {
		return manifest{}, nil, err
	}
	s := Summary{Format: format, Version: service.Version, Tool: tool, RequestSHA256: snapshot.Hash(request), ResponseSHA256: snapshot.Hash(result), Dependencies: len(files)}
	return manifest{s, files}, result, nil
}

func copyChecked(dst io.Writer, src io.Reader, limit int64, want string) (int64, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, limit+1))
	if err != nil {
		return n, err
	}
	if n > limit || hex.EncodeToString(h.Sum(nil)) != want {
		return n, invalid("size limit or digest mismatch")
	}
	return n, nil
}

func write(w *zip.Writer, m manifest, request, result []byte) error {
	header, err := json.Marshal(m)
	if err != nil || len(header) > maxManifest {
		return invalid("oversized replay manifest")
	}
	total := int64(len(header) + len(request) + len(result))
	for _, v := range []struct {
		name string
		data []byte
	}{
		{"replay.json", header}, {"request.json", request}, {"result.json", result},
	} {
		dst, err := w.Create(v.name)
		if err != nil {
			return err
		}
		if _, err := dst.Write(v.data); err != nil {
			return err
		}
	}
	for _, v := range m.Files {
		method := uint16(zip.Deflate)
		if strings.HasSuffix(v.Path, ".zip") || strings.HasSuffix(v.Path, ".7z") || strings.HasSuffix(v.Path, ".gz") || strings.HasSuffix(v.Path, ".gz.prefix") {
			method = zip.Store
		}
		dst, err := w.CreateHeader(&zip.FileHeader{Name: "store/" + v.Path, Method: method})
		if err != nil {
			return err
		}
		src, err := v.open()
		if err != nil {
			return err
		}
		n, err := copyChecked(dst, src, min(fileLimit(v.Path), maxTotal-total), v.Digest)
		src.Close()
		if err != nil {
			return err
		}
		total += n
	}
	return nil
}

// Export pins the exact request bytes and the complete canonical response.
// The archive digest travels independently from the ZIP.
func Export(root, layers, tool string, request []byte, path string) (Summary, error) {
	if root == "" || path == "" {
		return Summary{}, invalid("store and new ZIP path required")
	}
	m, result, err := evaluate(root, layers, tool, request)
	if err != nil {
		return Summary{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".replay-")
	if err != nil {
		return Summary{}, err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	w := zip.NewWriter(io.MultiWriter(tmp, h))
	err = write(w, m, request, result)
	if closeErr := w.Close(); err == nil {
		err = closeErr
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return Summary{}, err
	}
	if err := os.Link(tmp.Name(), path); err != nil {
		return Summary{}, err
	}
	m.ArchiveSHA256 = hex.EncodeToString(h.Sum(nil))
	return m.Summary, nil
}

func read(f *zip.File, path string, limit int64) ([]byte, error) {
	if f.Name != path || f.UncompressedSize64 > uint64(limit) {
		return nil, invalid("unexpected or oversized replay metadata")
	}
	src, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	b, err := io.ReadAll(io.LimitReader(src, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, invalid("invalid replay metadata")
	}
	return b, nil
}

func extract(stage string, f *zip.File, item file) error {
	if !validPath(item.Path) || f.Name != "store/"+item.Path || !snapshot.DigestPattern.MatchString(item.Digest) {
		return invalid("unknown replay dependency")
	}
	path := filepath.Join(stage, filepath.FromSlash(item.Path))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
	if err != nil {
		return err
	}
	_, err = copyChecked(dst, src, int64(f.UncompressedSize64), item.Digest)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	return err
}

// Restore requires a detached pin and a fresh destination. Install only
// after a second execution using the extracted store alone. Both the result
// and the complete sorted dependency list must match byte for byte.
func Restore(root, path, pin string) (Summary, error) {
	if !snapshot.DigestPattern.MatchString(pin) || root == "" || path == "" {
		return Summary{}, invalid("new store, archive and archive SHA-256 required")
	}
	root = filepath.Clean(root)
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		return Summary{}, invalid("expected a new destination")
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxTotal+(16<<20) {
		return Summary{}, invalid("expected a bounded regular ZIP")
	}
	f, err := os.Open(path)
	if err != nil {
		return Summary{}, err
	}
	defer f.Close()
	if _, err := copyChecked(io.Discard, f, st.Size(), pin); err != nil {
		return Summary{}, err
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil || len(z.File) < 4 || len(z.File) > 3+maxFiles {
		return Summary{}, invalid("invalid replay archive")
	}
	var total uint64
	for _, item := range z.File {
		cap := uint64(fileLimit(strings.TrimPrefix(item.Name, "store/")))
		if !item.Mode().IsRegular() || item.UncompressedSize64 > cap || item.CompressedSize64 > cap+(1<<20) {
			return Summary{}, invalid("invalid replay member")
		}
		total += item.UncompressedSize64
	}
	if total > maxTotal {
		return Summary{}, invalid("replay exceeds 1 GiB")
	}
	header, err := read(z.File[0], "replay.json", maxManifest)
	if err != nil {
		return Summary{}, err
	}
	var m manifest
	if json.Unmarshal(header, &m) != nil || m.Version != service.Version || m.Format != format || len(m.Files) != len(z.File)-3 {
		return Summary{}, invalid("unexpected replay format, engine version or input count")
	}
	request, err := read(z.File[1], "request.json", service.MaxRequest)
	if err != nil || snapshot.Hash(request) != m.RequestSHA256 {
		return Summary{}, invalid("request digest mismatch")
	}
	result, err := read(z.File[2], "result.json", maxResult)
	if err != nil || snapshot.Hash(result) != m.ResponseSHA256 {
		return Summary{}, invalid("response digest mismatch")
	}
	stage, err := os.MkdirTemp(filepath.Dir(root), ".restore-replay-")
	if err != nil {
		return Summary{}, err
	}
	defer os.RemoveAll(stage)
	for i, item := range m.Files {
		if err := extract(stage, z.File[i+3], item); err != nil {
			return Summary{}, err
		}
	}
	check, actual, err := evaluate(stage, "", m.Tool, request)
	if err != nil {
		return Summary{}, err
	}
	got, err := json.Marshal(check)
	if err != nil || !bytes.Equal(header, got) || !bytes.Equal(result, actual) {
		return Summary{}, invalid("replayed response or dependencies differ")
	}
	if m.Tool == "read_mobility_flows" {
		var q flows.Request
		if err := json.Unmarshal(request, &q); err != nil {
			return Summary{}, err
		}
		if err := flows.VerifyRebuild(context.Background(), stage, q.SnapshotID); err != nil {
			return Summary{}, err
		}
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		return Summary{}, invalid("destination appeared during verification")
	}
	if err := os.Rename(stage, root); err != nil {
		return Summary{}, err
	}
	check.ArchiveSHA256 = pin
	return check.Summary, nil
}
