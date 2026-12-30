package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fileprobe"
	"github.com/xyzzylabs/civic-data-mcp/internal/resources"
)

// Only the operator can choose a local path. Project one static file into
// a manifest fragment. Its public identity still needs operator review.
func sampleLayer(path, files, day, layer string, raster bool, limit int) ([]byte, error) {
	invalid := errors.New("expected a static GeoPackage, date, and private sample directory")
	info, e := os.Lstat(path)
	dir, err := os.Lstat(files)
	_, badDate := time.Parse(time.DateOnly, day)
	if e != nil || err != nil || badDate != nil || !dir.IsDir() || !info.Mode().IsRegular() || info.Size() < 1024 || info.Size() > 4<<30 || limit < 1 || limit > 256 {
		return nil, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.CopyN(h, f, info.Size()); err != nil {
		return nil, invalid
	}
	raw, s, err := fileprobe.CaptureLayer(f, info.Size(), info.Size(), fmt.Sprintf("%x", h.Sum(nil)), layer, raster, limit)
	if err != nil {
		return nil, err
	}
	now, err := f.Stat()
	if err != nil || !os.SameFile(info, now) || now.Size() != info.Size() || !info.ModTime().Equal(now.ModTime()) {
		return nil, invalid
	}
	pin := snapshot.Hash(raw)
	out, err := os.OpenFile(filepath.Join(files, pin), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return nil, errors.New("cannot create new layer sample")
	}
	_, err = out.Write(raw)
	if closeErr := out.Close(); err != nil || closeErr != nil {
		return nil, errors.New("incomplete layer sample")
	}
	return json.Marshal(struct {
		Name    string            `json:"name"`
		Kind    string            `json:"kind"`
		Capture resources.Capture `json:"capture"`
	}{s.Layer, "gpkg_layer", resources.Capture{SHA: pin, Scope: "sample", AccessDate: day}})
}
