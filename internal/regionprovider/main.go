// Package regionprovider initializes verified release bindings for a single
// offline provider process before serving discovery or a tool call.
package regionprovider

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

// Main is for readers that use municipal mappings but do not list packs.
func Main(name string, host bool, build func(module.Runtime) ([]module.Tool, error)) {
	WithLibrary(name, host, func(rt module.Runtime, _ []regions.Pack) ([]module.Tool, error) { return build(rt) })
}

func WithLibrary(name string, host bool, build func(module.Runtime, []regions.Pack) ([]module.Tool, error)) {
	module.ConfiguredMain(name, module.Capabilities{Host: host, Packs: true}, func(rt module.Runtime) ([]module.Tool, error) {
		lib, err := regions.DecodeAll(rt.Packs)
		if err != nil {
			return nil, err
		}
		if err = regions.Bind(lib); err != nil {
			return nil, err
		}
		return build(rt, lib)
	})
}
