package portals

import (
	"context"
	"net/url"
	"path"
	"strings"
)

type fileRouteKey struct{}

// Restrict one-hop static aliases to a verified publisher file request.
// No DataStore, API request, token-protected file, query string or arbitrary
// destination from the catalogue can opt in. Replay repeats the same checks.
func validFileLocation(ctx context.Context, raw, target string) bool {
	r, ok := ctx.Value(fileRouteKey{}).(ckanResource)
	if !ok || len(target) > 2048 || strings.ContainsAny(target, "?#\\") || strings.ContainsAny(raw, "?#\\") {
		return false
	}
	from, err := url.Parse(raw)
	if err != nil || from.Scheme != "https" || from.User != nil || from.RawPath != "" || from.Opaque != "" || from.Path != path.Clean(from.Path) {
		return false
	}
	to, err := url.Parse(target)
	if err != nil || to.Scheme != "https" || to.User != nil || to.RawPath != "" || to.Opaque != "" || to.Path != path.Clean(to.Path) || to.String() != target || strings.ContainsAny(to.Path, "%\\?#\x00\r\n") {
		return false
	}
	switch strings.ToLower(strings.Trim(string(r.TokenRequired), "\" ")) {
	case "", "no", "false", "null":
	default:
		return false
	}
	switch from.Host {
	case "dadesobertes.seu-e.cat":
		return to.Host == "dadesobertes-etl.seu-e.cat" && from.Path == to.Path && strings.HasPrefix(to.Path, "/csv/") && strings.HasSuffix(strings.ToLower(to.Path), ".csv")
	case "opendata-ajuntament.barcelona.cat":
		parts := strings.Split(from.Path, "/")
		if len(parts) != 7 || parts[1] != "data" || parts[2] != "dataset" || !ckanUUID.MatchString(parts[3]) || parts[4] != "resource" || parts[5] != r.ID || !ckanUUID.MatchString(r.ID) || parts[6] != "download" {
			return false
		}
		if to.Host != from.Host || !(strings.HasPrefix(to.Path, "/resources/bcn/") || strings.HasPrefix(to.Path, "/resources/sedac/") || strings.HasPrefix(to.Path, "/resources/auto/trimestral/")) || path.Base(to.Path) != r.Name {
			return false
		}
		switch strings.ToLower(path.Ext(r.Name)) {
		case ".csv", ".json", ".geojson":
			return true
		}
	}
	return false
}
