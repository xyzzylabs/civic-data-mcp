// Package bundle moves one replayable receipt and exactly its verified
// source snapshots between stores. It is intentionally CLI only.
package bundle

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
)

const (
	format       = "civic-evidence/v1"
	maxSnapshots = 16
	maxTotal     = 1 << 30
	maxReceipt   = 8 << 20
	maxManifest  = 64 << 10
	maxIndex     = 96 << 20
	maxSource    = 128 << 20
)

type Summary struct {
	Format        string   `json:"format"`
	EvidenceID    string   `json:"evidence_id"`
	ResultSHA256  string   `json:"result_sha256"`
	ReceiptSHA256 string   `json:"receipt_sha256"`
	SnapshotIDs   []string `json:"snapshot_ids"`
}

func invalid(msg string) error { return &snapshot.Error{Code: "invalid_bundle", Message: msg} }

func replay(root, id string) (Summary, []byte, map[string]snapshot.Manifest, error) {
	r, err := service.GetEvidence(root, service.Lookup{EvidenceID: id})
	if err != nil {
		return Summary{}, nil, nil, err
	}
	if r.Flows != nil || r.Traffic != nil || r.Gauges != nil {
		return Summary{}, nil, nil, invalid("use export_replay with the original mobility tool and query")
	}
	body, err := json.Marshal(r)
	if err != nil || len(body) > maxReceipt || r.EvidenceID != id {
		return Summary{}, nil, nil, invalid("invalid or oversized receipt")
	}
	sources := map[string]snapshot.Manifest{r.SnapshotID: r.Source}
	for _, s := range r.Additional {
		sources[s.ID] = s.Source
	}
	if r.StatusSource != nil && r.History != nil {
		sources[r.History.Request.StatusID] = *r.StatusSource
	}
	if len(sources) > maxSnapshots {
		return Summary{}, nil, nil, invalid("snapshot limit exceeded")
	}
	s := Summary{Format: format, EvidenceID: id, ResultSHA256: r.ResultSHA256, ReceiptSHA256: snapshot.Hash(body)}
	for k := range sources {
		if !snapshot.DigestPattern.MatchString(k) {
			return Summary{}, nil, nil, invalid("invalid snapshot ID")
		}
		s.SnapshotIDs = append(s.SnapshotIDs, k)
	}
	slices.Sort(s.SnapshotIDs)
	return s, body, sources, nil
}

// Export never overwrites a file. Check provenance again while streaming
// to detect a file that changed after replay.
func Export(root, evidenceID, output string) (Summary, error) {
	if output == "" {
		return Summary{}, invalid("output file required")
	}
	s, receipt, sources, err := replay(root, evidenceID)
	if err != nil {
		return Summary{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(output), ".evidence-*")
	if err != nil {
		return Summary{}, err
	}
	defer os.Remove(tmp.Name())
	w := zip.NewWriter(tmp)
	err = writeArchive(w, s, receipt, sources, root)
	if closeErr := w.Close(); err == nil {
		err = closeErr
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return Summary{}, err
	}
	if err = os.Link(tmp.Name(), output); err != nil {
		return Summary{}, err
	}
	return s, nil
}

func writeArchive(w *zip.Writer, s Summary, receipt []byte, sources map[string]snapshot.Manifest, root string) error {
	header, err := json.Marshal(s)
	if err != nil || len(header) > maxManifest {
		return invalid("oversized bundle header")
	}
	total := int64(len(header) + len(receipt))
	for _, item := range []struct {
		name string
		data []byte
	}{{"bundle.json", header}, {"receipt.json", receipt}} {
		dst, err := w.Create(item.name)
		if err != nil {
			return err
		}
		if _, err = dst.Write(item.data); err != nil {
			return err
		}
	}
	for _, id := range s.SnapshotIDs {
		m := sources[id]
		raw, index := snapshot.Filenames(m)
		for _, item := range []struct {
			name, digest string
			limit        int64
		}{{"manifest.json", id, maxManifest}, {raw, m.Input.SHA256, maxSource}, {index, m.IndexSHA256, maxIndex}} {
			method := uint16(zip.Deflate)
			if item.name == "archive.zip" || item.name == "archive.7z" {
				method = zip.Store
			}
			dst, err := w.CreateHeader(&zip.FileHeader{Name: "store/" + id + "/" + item.name, Method: method})
			if err != nil {
				return err
			}
			src, err := os.Open(filepath.Join(root, id, item.name))
			if err != nil {
				return err
			}
			n, err := checkedCopy(dst, src, item.digest, min(item.limit, maxTotal-total))
			src.Close()
			if err != nil {
				return err
			}
			if item.name == raw && n != m.Bytes {
				return invalid("source size differs from manifest")
			}
			total += n
		}
	}
	return nil
}

func checkedCopy(dst io.Writer, src io.Reader, digest string, limit int64) (int64, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, limit+1))
	if err != nil {
		return n, err
	}
	if n > limit || hex.EncodeToString(h.Sum(nil)) != digest {
		return n, invalid("size limit or digest mismatch")
	}
	return n, nil
}

// Restore validates the entire archive in a private sibling directory.
// Renaming a complete store keeps partially restored data invisible.
func Restore(root, path string) (Summary, error) {
	if root == "" || path == "" {
		return Summary{}, invalid("new store and archive required")
	}
	root = filepath.Clean(root)
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		return Summary{}, invalid("restore requires a new store path")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxTotal+(8<<20) {
		return Summary{}, invalid("expected a bounded local ZIP file")
	}
	file, err := os.Open(path)
	if err != nil {
		return Summary{}, err
	}
	defer file.Close()
	z, err := zip.NewReader(file, info.Size())
	if err != nil {
		return Summary{}, invalid("cannot open ZIP")
	}
	if len(z.File) > 2+3*maxSnapshots {
		return Summary{}, invalid("too many ZIP entries")
	}
	files := members{}
	var total uint64
	for _, f := range z.File {
		if files[f.Name] != nil || !f.Mode().IsRegular() || f.UncompressedSize64 > maxSource || f.CompressedSize64 > maxSource+(1<<20) {
			return Summary{}, invalid("duplicate, oversized or non-regular ZIP entry")
		}
		files[f.Name] = f
		total += f.UncompressedSize64
	}
	if total > maxTotal {
		return Summary{}, invalid("bundle exceeds 1 GiB")
	}
	header, err := files.read("bundle.json", maxManifest)
	if err != nil {
		return Summary{}, err
	}
	var s Summary
	if json.Unmarshal(header, &s) != nil || s.Format != format || len(s.SnapshotIDs) == 0 || len(s.SnapshotIDs) > maxSnapshots || len(files) != 1+3*len(s.SnapshotIDs) {
		return Summary{}, invalid("unknown format or unexpected ZIP entries")
	}
	receipt, err := files.read("receipt.json", maxReceipt)
	if err != nil || snapshot.Hash(receipt) != s.ReceiptSHA256 {
		return Summary{}, invalid("receipt digest mismatch")
	}
	stage, err := os.MkdirTemp(filepath.Dir(root), ".restore-*")
	if err != nil {
		return Summary{}, err
	}
	defer os.RemoveAll(stage)
	for _, id := range s.SnapshotIDs {
		if err := files.restoreSnapshot(stage, id); err != nil {
			return Summary{}, err
		}
	}
	if len(files) != 0 {
		return Summary{}, invalid("unexpected ZIP entries")
	}
	got, body, _, err := replay(stage, s.EvidenceID)
	if err != nil {
		return Summary{}, err
	}
	wantHeader, err := json.Marshal(got)
	if err != nil || !bytes.Equal(header, wantHeader) || !bytes.Equal(receipt, body) {
		return Summary{}, invalid("receipt or source list differs from replay")
	}
	if err = os.Rename(stage, root); err != nil {
		return Summary{}, err
	}
	return got, nil
}

// Only names computed from validated IDs and known snapshot layouts can
// be read. No archive-supplied path is joined to a filesystem directory.
type members map[string]*zip.File

func (files members) open(name string, limit int64) (io.ReadCloser, error) {
	f := files[name]
	if f == nil || f.UncompressedSize64 > uint64(limit) {
		return nil, invalid("missing or oversized ZIP entry")
	}
	delete(files, name)
	return f.Open()
}

func (files members) read(name string, limit int64) ([]byte, error) {
	src, err := files.open(name, limit)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	return io.ReadAll(io.LimitReader(src, limit+1))
}

func (files members) restoreSnapshot(stage, id string) error {
	if !snapshot.DigestPattern.MatchString(id) {
		return invalid("invalid snapshot ID")
	}
	prefix := "store/" + id + "/"
	body, err := files.read(prefix+"manifest.json", maxManifest)
	if err != nil {
		return err
	}
	var m snapshot.Manifest
	if snapshot.Hash(body) != id || json.Unmarshal(body, &m) != nil {
		return invalid("snapshot manifest mismatch")
	}
	dir := filepath.Join(stage, id)
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "manifest.json"), body, 0400); err != nil {
		return err
	}
	raw, index := snapshot.Filenames(m)
	for _, item := range []struct {
		name, digest string
		limit        int64
	}{{raw, m.Input.SHA256, maxSource}, {index, m.IndexSHA256, maxIndex}} {
		src, err := files.open(prefix+item.name, item.limit)
		if err != nil {
			return err
		}
		dst, err := os.OpenFile(filepath.Join(dir, item.name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0400)
		if err != nil {
			src.Close()
			return err
		}
		n, err := checkedCopy(dst, src, item.digest, item.limit)
		src.Close()
		if closeErr := dst.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		if item.name == raw && n != m.Bytes {
			return invalid("source size differs from manifest")
		}
	}
	return nil
}
