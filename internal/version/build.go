// Package version provides the shared release and reproducible build metadata.
package version

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"io"
	"os"
	"runtime"
	"runtime/debug"
)

const Version = "0.57.0-rc.1"

type Build struct {
	Version  string `json:"version"`
	Go       string `json:"go"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Revision string `json:"revision,omitempty"`
	Modified string `json:"modified,omitempty"`
	Source   string `json:"source_sha256,omitempty"`
	Binary   string `json:"executable_sha256,omitempty"`
}

func BuildInfo(binary bool, sourceDigest string) Build {
	b := Build{Version: Version, Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if snapshot.DigestPattern.MatchString(sourceDigest) {
		b.Source = sourceDigest
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				b.Revision = s.Value
			case "vcs.modified":
				b.Modified = s.Value
			}
		}
	}
	if binary {
		if path, err := os.Executable(); err == nil {
			if f, err := os.Open(path); err == nil {
				defer f.Close()
				h := sha256.New()
				if _, err = io.Copy(h, f); err == nil {
					b.Binary = hex.EncodeToString(h.Sum(nil))
				}
			}
		}
	}
	return b
}
