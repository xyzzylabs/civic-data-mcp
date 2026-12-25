package module

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	maxPacks      = 64
	maxPackSize   = 2 << 20
	maxTotalPacks = 8 << 20
	maxSettings   = 64 << 10
	settingsKey   = "CIVIC_PROVIDER_RUNTIME"
)

// PackSpec is local operator configuration. Only digests are exposed to clients.
type PackSpec struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type Capabilities struct {
	Packs bool `json:"packs,omitempty"`
	Host  bool `json:"host,omitempty"`
}

// Runtime is supplied out of band to explicitly opted-in executables.
// No store paths or module commands are shared between providers.
type Runtime struct {
	Packs          [][]byte
	Tools          []string
	RegistrySHA256 string
	SchemaSHA256   string
}

type settings struct {
	Files          []PackSpec `json:"files,omitempty"`
	Tools          []string   `json:"tools,omitempty"`
	RegistrySHA256 string     `json:"registry_sha256,omitempty"`
	SchemaSHA256   string     `json:"schema_sha256,omitempty"`
}

// SelectPacks expands an explicitly selected directory once, in lexical order.
// Directory membership is frozen in a lock, never rediscovered at replay.
func SelectPacks(paths []string) ([]PackSpec, error) {
	var files []PackSpec
	for _, path := range paths {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) > 4096 {
			return nil, fmt.Errorf("pack requires a clean absolute path")
		}
		st, err := os.Lstat(path)
		if err != nil {
			return nil, fmt.Errorf("cannot access selected pack")
		}
		if st.IsDir() {
			f, err := os.Open(path)
			if err != nil {
				return nil, fmt.Errorf("cannot open pack directory")
			}
			entries, err := f.ReadDir(1025)
			f.Close()
			if (err != nil && err != io.EOF) || len(entries) > 1024 {
				return nil, fmt.Errorf("invalid or oversized pack directory")
			}
			var names []string
			for _, entry := range entries {
				if strings.HasSuffix(entry.Name(), ".json") {
					names = append(names, entry.Name())
				}
			}
			if len(names) == 0 {
				return nil, fmt.Errorf("pack directory has no JSON documents")
			}
			slices.Sort(names)
			for _, name := range names {
				files = append(files, PackSpec{Path: filepath.Join(path, name)})
			}
		} else {
			files = append(files, PackSpec{Path: path})
		}
		if len(files) > maxPacks {
			return nil, fmt.Errorf("at most %d metadata packs", maxPacks)
		}
	}
	_, err := readPacks(files, true)
	return files, err
}

// Providers independently hash the same bytes they decode. A modified or
// missing file cannot silently change the meaning of an existing session.
func readPacks(files []PackSpec, pin bool) ([][]byte, error) {
	if len(files) > maxPacks {
		return nil, fmt.Errorf("too many metadata packs")
	}
	var out [][]byte
	total := 0
	seen := map[string]bool{}
	for i, s := range files {
		bad := fmt.Errorf("metadata pack %d is invalid, missing or changed", i+1)
		if !filepath.IsAbs(s.Path) || filepath.Clean(s.Path) != s.Path || len(s.Path) > 4096 || (!pin && !snapshot.DigestPattern.MatchString(s.SHA256)) {
			return nil, bad
		}
		st, err := os.Lstat(s.Path)
		if err != nil || !st.Mode().IsRegular() || st.Size() < 2 || st.Size() > maxPackSize || int64(total)+st.Size() > maxTotalPacks {
			return nil, bad
		}
		f, err := os.Open(s.Path)
		if err != nil {
			return nil, bad
		}
		b, err := io.ReadAll(io.LimitReader(f, maxPackSize+1))
		f.Close()
		if err != nil || int64(len(b)) != st.Size() || !jsoncheck.UniqueJSON(b) || bytes.TrimSpace(b)[0] != '{' {
			return nil, bad
		}
		sum := snapshot.Hash(b)
		if seen[sum] || (!pin && sum != s.SHA256) {
			return nil, bad
		}
		if pin {
			files[i].SHA256 = sum
		}
		seen[sum] = true
		total += len(b)
		out = append(out, b)
	}
	return out, nil
}

func packHash(specs []PackSpec) string {
	ids := make([]string, len(specs))
	for i, s := range specs {
		ids[i] = s.SHA256
	}
	b, _ := json.Marshal(ids)
	return snapshot.Hash(b)
}
func readRuntime(c Capabilities) (Runtime, error) {
	var rt Runtime
	raw := os.Getenv(settingsKey)
	if raw == "" {
		return rt, nil
	}
	var s settings
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) > maxSettings || !jsoncheck.UniqueJSON([]byte(raw)) || dec.Decode(&s) != nil || len(s.Tools) > maxTotalTools+3 || (!c.Packs && len(s.Files) > 0) || (!c.Host && len(s.Tools) > 0) {
		return rt, invalidRequest()
	}
	data, err := readPacks(s.Files, false)
	if err != nil {
		return rt, failure("pack_changed", "metadata pack changed or unavailable, review the installation")
	}
	if c.Host && s.RegistrySHA256 != "" && c.Packs && s.RegistrySHA256 != packHash(s.Files) {
		return rt, invalidRequest()
	}
	return Runtime{Packs: data, Tools: s.Tools, RegistrySHA256: s.RegistrySHA256, SchemaSHA256: s.SchemaSHA256}, nil
}

// ConfiguredMain opts into operator metadata or same-store capability hints.
// Ordinary v1 providers continue to receive the original clean environment.
func ConfiguredMain(name string, c Capabilities, build func(Runtime) ([]Tool, error)) {
	configured(name, &c, build)
}
