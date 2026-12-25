package catalog

import "strings"

// CityKey normalizes punctuation and accents without resolving aliases.
// Use it for stored identities, which a selected pack must never rewrite.
func CityKey(s string) string {
	return strings.ReplaceAll(normalize(s), " ", "-")
}

// CitySlug resolves a user-supplied name using only enabled regional aliases.
// Canonical slugs and official accents work with no metadata installed.
func CitySlug(s string) string {
	key := CityKey(s)
	if r := active.Load(); r != nil {
		if city := r.cityAliases[key]; city != "" {
			return city
		}
	}
	return key
}
