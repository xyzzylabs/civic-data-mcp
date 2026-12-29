package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type result struct {
	Schema string `json:"schema"`
	Items  []item `json:"items"`
}

type item struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Format    string `json:"format"`
	URLSHA256 string `json:"url_sha256"`
}

var validID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)

func validURL(s string) bool {
	// Check delimiters in the original text to catch empty queries and fragments.
	if len(s) > 2048 || strings.ContainsAny(s, "?#\\\"<>^`{}|") ||
		strings.IndexFunc(s, unicode.IsSpace) >= 0 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return false
		}
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(host)
		return err == nil && addr.Is6()
	}
	return !strings.ContainsAny(host, ":[]")
}

// Do not echo an address copied into one of the returned fields.
var embeddedURL = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://`)

func validText(s string, limit int) bool {
	return len(s) <= limit && strings.IndexFunc(s, unicode.IsControl) < 0 && !embeddedURL.MatchString(s)
}

func project(resources []resource) (result, bool) {
	out := result{Schema: "resource_inventory_result/v1", Items: make([]item, 0, len(resources))}
	seen := make(map[string]bool, len(resources))
	for _, r := range resources {
		if !validID.MatchString(r.id) || seen[r.id] ||
			r.name == "" || strings.TrimSpace(r.name) != r.name ||
			!validText(r.name, 256) || !validText(r.format, 32) || !validURL(r.url) {
			return result{}, false
		}
		seen[r.id] = true
		// Hash the decoded JSON string without URL normalization or re-encoding.
		sum := sha256.Sum256([]byte(r.url))
		out.Items = append(out.Items, item{
			ID: r.id, Name: r.name, Format: r.format, URLSHA256: hex.EncodeToString(sum[:]),
		})
	}
	slices.SortFunc(out.Items, func(a, b item) int { return cmp.Compare(a.ID, b.ID) })
	return out, true
}
