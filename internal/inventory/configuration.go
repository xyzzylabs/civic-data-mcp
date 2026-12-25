package inventory

import (
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/version"
)

// Configuration describes the tools available for this store. The full
// registry fills the capabilities after profile filtering. An external
// provider receives the host's effective selection at invocation time.
type Configuration struct {
	Profile        string        `json:"profile"`
	Online         bool          `json:"online"`
	Build          version.Build `json:"build"`
	RegistrySHA256 string        `json:"registry_sha256"`
	SchemaSHA256   string        `json:"schema_sha256"`
	Tools          []string      `json:"tools"`
}

const UniversalProfile = "universal"

func Universal(rt module.Runtime) *Configuration {
	return &Configuration{
		Profile: UniversalProfile, Build: version.BuildInfo(false, ""),
		RegistrySHA256: rt.RegistrySHA256, SchemaSHA256: rt.SchemaSHA256,
		Tools: slices.Clone(rt.Tools),
	}
}

// RestrictAccess hides executable arguments if this host has no compatible
// reader for the selected store. Named profiles keep their original hints.
func (cfg *Configuration) RestrictAccess(a *catalog.Access, profile string) {
	if a == nil || a.Tool == "" || slices.Contains(cfg.Tools, a.Tool) {
		return
	}
	if cfg.Profile == UniversalProfile {
		a.Requires = append(a.Requires, "tool:"+a.Tool)
		a.Tool = ""
		a.Arguments = nil
		return
	}
	a.Requires = append(a.Requires, "profile:"+profile)
}
