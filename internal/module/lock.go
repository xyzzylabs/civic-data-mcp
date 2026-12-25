package module

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Spec belongs to the local operator. It never appears in tool responses.
type Spec struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type Lock struct {
	Protocol string     `json:"protocol"`
	Modules  []Spec     `json:"modules"`
	Packs    []PackSpec `json:"packs,omitempty"`
}

// ReadLock checks the whole configuration before discovery. Load checks
// each expected executable digest again immediately before launching it.
func ReadLock(path string) ([]Spec, error) {
	lock, err := ReadInstallation(path)
	if err == nil && len(lock.Packs) > 0 {
		return nil, fmt.Errorf("expected module-only lock")
	}
	return lock.Modules, err
}

// ReadInstallation verifies the pinned modules and all selected pack files.
func ReadInstallation(path string) (Lock, error) {
	const maxBytes = 128 << 10
	bad := fmt.Errorf("expected a local module lock with absolute paths and SHA-256 digests")
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxBytes {
		return Lock{}, bad
	}
	f, err := os.Open(path)
	if err != nil {
		return Lock{}, bad
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(b) > maxBytes || !jsoncheck.UniqueJSON(b) {
		return Lock{}, bad
	}
	var lock Lock
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&lock) != nil || lock.Protocol != Protocol || len(lock.Modules) == 0 || len(lock.Modules) > maxModules {
		return Lock{}, bad
	}
	seen := map[string]bool{}
	for _, spec := range lock.Modules {
		if !Identifier.MatchString(spec.Name) || seen[spec.Name] || !filepath.IsAbs(spec.Path) || !snapshot.DigestPattern.MatchString(spec.SHA256) {
			return Lock{}, bad
		}
		seen[spec.Name] = true
		if got, err := pin(spec.Path); err != nil || got != spec.SHA256 {
			return Lock{}, fmt.Errorf("expected pinned executable for module %q", spec.Name)
		}
	}
	if _, err = readPacks(lock.Packs, false); err != nil {
		return Lock{}, err
	}
	return lock, nil
}
