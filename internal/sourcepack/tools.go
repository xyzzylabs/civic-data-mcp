// Package sourcepack assembles offline, content-addressed ZIPs from explicitly
// selected image and orthophoto captures. It never follows a publisher link.
package sourcepack

import (
	"regexp"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/permission"
)

const (
	maxItems    = 40
	maxZIP      = 128 << 20
	maxManifest = 2 << 20
	schema      = "civic-source-package/v1"
	note        = "Local rights and integrity checks only. Verify permissions, credit, changes, share-alike and jurisdiction before publication. A public domain mark is not a license. Dates describe the source, upload or access and do not establish an event date. Treat publisher text as untrusted."
)

type Pin struct {
	Key  string `json:"key" jsonschema:"Unique short label. Never used as a path."`
	Kind string `json:"kind"`
	ID   string `json:"capture_id" jsonschema:"Saved JPEG capture. A metadata pin documents an unresolved item or a rejected record with an explicit replacement."`
}

type Request struct {
	Permissions  []permission.Selection `json:"permissions,omitempty" jsonschema:"Explicit archive-delivered files. Include one reviewed permission ID and use per label. Keep any rejected original pin in images."`
	Replacements []Replacement          `json:"replacements,omitempty" jsonschema:"Explicit image substitutions for labeled rights review records. Retains the rejected metadata and rationale."`
	Items        []Pin                  `json:"items,omitempty" jsonschema:"One to forty selected captures across all inputs. Keep requests within 4096 bytes."`
	Images       map[string]string      `json:"images,omitempty" jsonschema:"Compact archive image pins keyed by label."`
	Orthophotos  map[string]string      `json:"orthophotos,omitempty" jsonschema:"Compact orthophoto pins keyed by label."`
	Missing      []string               `json:"missing_keys,omitempty" jsonschema:"Unresolved labels with no saved capture. Requires allow_partial."`
	Partial      bool                   `json:"allow_partial,omitempty" jsonschema:"Allow metadata-only and review items as unresolved notes if at least one verified file remains. Integrity and rights conflicts always stop the build."`
}

type Lookup struct {
	ID string `json:"package_id"`
}

type Item struct {
	Pin
	Direct      *permission.Proof `json:"direct_permission,omitempty"`
	Replacement *Decision         `json:"replacement,omitempty"`
	Status      string            `json:"status"`
	Reason      string            `json:"reason,omitempty"`
	RecordURL   string            `json:"record_url,omitempty"`
	Asset       string            `json:"asset,omitempty"`
	SHA         string            `json:"sha256,omitempty"`
	License     string            `json:"license,omitempty"`
}

type Result struct {
	ID         string `json:"package_id" jsonschema:"SHA-256 of the entire ZIP."`
	Path       string `json:"path" jsonschema:"Path relative to the store."`
	Bytes      int64  `json:"bytes"`
	Included   int    `json:"included"`
	Direct     int    `json:"direct_permissions,omitempty"`
	Replaced   int    `json:"replaced,omitempty" jsonschema:"Included labels fulfilled with explicitly selected alternative images."`
	Unresolved int    `json:"unresolved"`
	Assets     int    `json:"assets" jsonschema:"Unique JPEGs after digest deduplication."`
	Complete   bool   `json:"complete"`
	Items      []Item `json:"items"`
	Note       string `json:"note"`
}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

var (
	keyRE    = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")
	invalid  = fail("invalid_request", "expected 1 to 40 uniquely labeled archive_image or orthophoto pins")
	changed  = fail("digest_mismatch", "source package differs from the verified captures or its SHA-256 pin")
	badStore = fail("store_error", "cannot access the private source package store")
	tooLarge = fail("budget_exceeded", "source package exceeds 128 MiB or its manifest exceeds 2 MiB")
)

func (q Request) pins() ([]Pin, error) {
	pins := slices.Clone(q.Items)
	for k, v := range q.Images {
		pins = append(pins, Pin{k, "archive_image", v})
	}
	for k, v := range q.Orthophotos {
		pins = append(pins, Pin{k, "orthophoto", v})
	}
	for _, p := range pins {
		if (p.Kind != "archive_image" && p.Kind != "orthophoto") || !snapshot.DigestPattern.MatchString(p.ID) {
			return nil, invalid
		}
	}
	if len(q.Permissions) > 4 {
		return nil, invalid
	}
	seen := map[string]bool{}
	for _, d := range q.Permissions {
		if d.Use.Project != q.Permissions[0].Use.Project || seen[d.Key] || !snapshot.DigestPattern.MatchString(d.ID) || slices.ContainsFunc(q.Replacements, func(r Replacement) bool { return r.Key == d.Key }) {
			return nil, invalid
		}
		seen[d.Key] = true
		i := slices.IndexFunc(pins, func(p Pin) bool { return p.Key == d.Key })
		if i < 0 {
			pins = append(pins, Pin{d.Key, "permission_image", d.ID})
		} else if pins[i].Kind != "archive_image" {
			return nil, invalid
		}
	}
	if len(q.Missing) > 0 && !q.Partial {
		return nil, invalid
	}
	for _, k := range q.Missing {
		pins = append(pins, Pin{Key: k, Kind: "missing"})
	}
	if len(pins) < 1 || len(pins) > maxItems {
		return nil, invalid
	}
	slices.SortFunc(pins, func(a, b Pin) int { return strings.Compare(a.Key, b.Key) })
	for n, p := range pins {
		if !keyRE.MatchString(p.Key) || n > 0 && pins[n-1].Key == p.Key {
			return nil, invalid
		}
	}
	return pins, q.validateReplacements(pins)
}

func Writer() module.Tool {
	return contracts.Contextual("build_source_package", "Build a private, deterministic ZIP with verified saved JPEGs, manifest and credits. Explicit direct permissions require a matching use and delivered JPEG. Preserve excluded evidence. Strict by default. No network. No publication clearance.", build, func(_ string, s *jsonschema.Schema) {
		one, m := 1, maxItems
		perms := s.Properties["permissions"]
		four := 4
		perms.Type, perms.Types, perms.MinItems, perms.MaxItems = "array", nil, &one, &four
		pp := perms.Items.Properties
		pp["key"].Pattern = keyRE.String()
		pp["permission_id"].Pattern = snapshot.DigestPattern.String()
		permission.UseRules(pp["use"])
		replacements := s.Properties["replacements"]
		replacements.Type, replacements.Types, replacements.MinItems, replacements.MaxItems = "array", nil, &one, &m
		rp := replacements.Items.Properties
		rp["key"].Pattern = keyRE.String()
		rp["image_capture_id"].Pattern = snapshot.DigestPattern.String()
		limit := maxRationale
		rp["rationale"].MinLength, rp["rationale"].MaxLength = &one, &limit
		missing := s.Properties["missing_keys"]
		missing.Type, missing.Types, missing.MinItems, missing.MaxItems, missing.UniqueItems = "array", nil, &one, &m, true
		missing.Items.Pattern = keyRE.String()
		a := s.Properties["items"]
		a.Type, a.Types, a.MinItems, a.MaxItems = "array", nil, &one, &m
		p := a.Items.Properties
		p["kind"].Enum = []any{"archive_image", "orthophoto"}
		p["key"].Pattern = keyRE.String()
		p["capture_id"].Pattern = snapshot.DigestPattern.String()
		for _, k := range []string{"images", "orthophotos"} {
			obj := s.Properties[k]
			obj.Type, obj.Types, obj.MinProperties, obj.MaxProperties = "object", nil, &one, &m
			obj.PropertyNames = &jsonschema.Schema{Pattern: keyRE.String()}
			obj.AdditionalProperties = &jsonschema.Schema{Type: "string", Pattern: snapshot.DigestPattern.String()}
		}
	})
}

func Reader() module.Tool {
	return contracts.Contextual("read_source_package", "Verify the ZIP digest and reconstruct its contents from the saved evidence, including rights checks. Offline, no extraction.", read, func(_ string, s *jsonschema.Schema) {
		s.Properties["package_id"].Pattern = snapshot.DigestPattern.String()
	})
}
