package sourcepack

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/version"
)

// Handoff is the verifier's statement about one exact manifest, not a signature.
type Handoff struct {
	Schema   string `json:"schema"`
	Package  string `json:"package_id"`
	SHA      string `json:"manifest_sha256"`
	Version  string `json:"producer_version"`
	Verified string `json:"verified_at"`
}

// ExportHandoff is restricted to the offline operator CLI. Write the receipt
// last so that a partial export never has a successful completion marker.
func ExportHandoff(ctx context.Context, root, out string, in io.Reader) (Handoff, error) {
	raw, err := io.ReadAll(io.LimitReader(in, 4097))
	var fields map[string]string
	if err != nil || len(raw) > 4096 || !jsoncheck.UniqueJSON(raw) || json.Unmarshal(raw, &fields) != nil || len(fields) != 1 || !snapshot.DigestPattern.MatchString(fields["package_id"]) || out == "" {
		return Handoff{}, invalid
	}
	verified, err := Verify(ctx, root, fields["package_id"])
	if err != nil {
		return Handoff{}, err
	}
	data, err := manifestBytes(root, verified)
	if err != nil {
		return Handoff{}, err
	}
	if err = ctx.Err(); err != nil {
		return Handoff{}, err
	}
	receipt := Handoff{"civic-source-handoff/v1", verified.ID, snapshot.Hash(data), version.Version, time.Now().UTC().Format(time.RFC3339)}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return Handoff{}, err
	}
	if err = os.Mkdir(out, 0700); err != nil {
		return Handoff{}, fail("store_error", "choose a new handoff directory under an existing private parent")
	}
	dir, err := os.OpenRoot(out)
	if err != nil {
		return Handoff{}, badStore
	}
	defer dir.Close()
	write := func(name string, b []byte) error {
		f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return badStore
		}
		_, err = f.Write(b)
		if f.Close() != nil || err != nil {
			dir.Remove(name)
			return badStore
		}
		return nil
	}
	if err = write("manifest.json", data); err != nil {
		return Handoff{}, err
	}
	if err = write("receipt.json", append(encoded, '\n')); err != nil {
		dir.Remove("manifest.json")
		return Handoff{}, err
	}
	return receipt, nil
}

// Recheck the ZIP while copying the manifest from that same byte stream.
// The writer uses zip.Store. No decompression, extraction or path traversal.
func manifestBytes(root string, v Result) ([]byte, error) {
	dir, err := directory(root, false)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	name := v.ID + ".zip"
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() != v.Bytes || v.Bytes > maxZIP {
		return nil, changed
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, badStore
	}
	defer f.Close()
	if inside, err := f.Stat(); err != nil || !os.SameFile(info, inside) {
		return nil, changed
	}
	z, err := zip.NewReader(f, v.Bytes)
	if err != nil || len(z.File) != v.Assets+2 {
		return nil, changed
	}
	m := z.File[v.Assets]
	if m.Name != "manifest.json" || m.Method != zip.Store || m.UncompressedSize64 != m.CompressedSize64 || m.CompressedSize64 > maxManifest {
		return nil, changed
	}
	offset, err := m.DataOffset()
	n := int64(m.CompressedSize64)
	if err != nil || offset < 0 || offset > v.Bytes-n {
		return nil, changed
	}
	h := sha256.New()
	var buf bytes.Buffer
	if _, err = io.CopyN(h, f, offset); err != nil {
		return nil, changed
	}
	if _, err = io.CopyN(io.MultiWriter(h, &buf), f, n); err != nil {
		return nil, changed
	}
	if size, err := io.Copy(h, io.LimitReader(f, v.Bytes-offset-n+1)); err != nil || size != v.Bytes-offset-n || hex.EncodeToString(h.Sum(nil)) != v.ID {
		return nil, changed
	}
	return buf.Bytes(), nil
}
