package integration_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Check production sources directly, including files behind build tags.
// Tests can use cross-layer fixtures. Declarations and provider rules cannot
// silently pull in the command layer, research workflows or the MCP server.
func TestPackageBoundaries(t *testing.T) {
	const project = "github.com/xyzzylabs/civic-data-mcp/"
	for _, layer := range []string{"core", "adapters", "portaljoin", "portals"} {
		t.Run(layer, func(t *testing.T) {
			err := filepath.WalkDir(filepath.Join("..", "internal", layer), func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return nil
				}
				f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
				if err != nil {
					return err
				}
				for _, spec := range f.Imports {
					name, err := strconv.Unquote(spec.Path.Value)
					if err != nil {
						return err
					}
					pkg, local := strings.CutPrefix(name, project)
					forbidden := strings.HasPrefix(name, "github.com/modelcontextprotocol/go-sdk/")
					if local {
						switch {
						case layer == "core":
							forbidden = !strings.HasPrefix(pkg, "internal/core/")
						case strings.HasPrefix(pkg, "cmd/"), pkg == "internal/research", pkg == "internal/service", pkg == "internal/window":
							forbidden = true
						case layer == "portaljoin":
							forbidden = strings.HasPrefix(pkg, "internal/adapters/")
						case layer == "portals":
							forbidden = pkg == "internal/acquire" || strings.HasPrefix(pkg, "internal/packs")
						}
					}
					if forbidden {
						t.Errorf("%s imports %s outside its layer", path, name)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
