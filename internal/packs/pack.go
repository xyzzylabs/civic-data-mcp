// Package packs supplies the full distribution's built-in catalog and
// local import command. Standalone providers use regions directly.
package packs

import (
	"bytes"
	_ "embed"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs/catalonia"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

//go:embed barcelona.json
var barcelona []byte

type Pack = regions.Pack
type Source = regions.Source

func Native(file string, energy, levels bool) snapshot.Adapter {
	return regions.Native(file, energy, levels)
}

func ValidURL(raw string) bool { return regions.ValidURL(raw) }

func invalid(m string) error { return &snapshot.Error{Code: "invalid_pack", Message: m} }

func decode(r io.Reader) (Pack, error) { return regions.Decode(r) }

func Load(path string) (Pack, error) {
	if path == "" {
		return decode(bytes.NewReader(barcelona))
	}
	f, err := os.Open(path)
	if err != nil {
		return Pack{}, invalid("cannot open operator pack")
	}
	defer f.Close()
	return decode(f)
}

// Library exposes the bundled cities together. An explicit operator pack
// replaces the entire list so it cannot silently enable any other downloads.
func Library(path string) ([]Pack, error) {
	if path != "" {
		p, err := Load(path)
		if err != nil {
			return nil, err
		}
		return []Pack{p}, nil
	}
	files, err := catalonia.Files.ReadDir(".")
	if err != nil {
		return nil, err
	}
	raw := [][]byte{barcelona}
	for _, f := range files {
		b, err := catalonia.Files.ReadFile(f.Name())
		if err != nil {
			return nil, err
		}
		raw = append(raw, b)
	}
	lib, err := regions.DecodeAll(raw)
	if err != nil {
		return nil, err
	}
	for i, city := range lib {
		if city.Name == "" || city.Code == "" {
			return nil, invalid("missing bundled city metadata")
		}
		if i == 0 {
			continue
		}
		if city.City+".json" != files[i-1].Name() {
			return nil, invalid("invalid bundled city")
		}
		for _, s := range city.Sources {
			if !strings.HasPrefix(s.Key, city.City+"-") {
				return nil, invalid("invalid bundled source key")
			}
		}
	}
	return lib, nil
}

// Import installs the exact local edition declared by one operator pack key.
// Only this CLI path accepts a file. Remote refresh is a separate operation.
func Import(root, packPath, key, archive string) (snapshot.Snapshot, error) {
	if packPath == "" || archive == "" || key == "" {
		return snapshot.Snapshot{}, invalid("supply a pack, source key and local archive")
	}
	p, err := Load(packPath)
	if err != nil {
		return snapshot.Snapshot{}, err
	}
	s, ok := p.Find(key)
	if !ok || filepath.Base(archive) != s.Input.File {
		return snapshot.Snapshot{}, invalid("expected a registered source key and matching archive basename")
	}
	if info, err := os.Lstat(archive); err != nil || !info.Mode().IsRegular() {
		return snapshot.Snapshot{}, invalid("expected a local regular file")
	}
	return snapshot.ImportPinned(root, archive, s.Month, s.Adapter(), s.Input, s.AccessDate)
}
