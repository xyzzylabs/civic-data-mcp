package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type result struct {
	Schema  string  `json:"schema"`
	Entries []keyed `json:"entries"`
}

type keyed struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

var (
	validID  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	dnsLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	ipPart   = regexp.MustCompile(`^([0-9]+|0[xX][0-9A-Fa-f]+)$`)
)

// Check the entire authority so a port or bracketed literal cannot be lost.
func validHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	if strings.EqualFold(labels[len(labels)-1], "localhost") {
		return false
	}
	// Include shortened and numeric IPv4 spellings.
	numeric := len(labels) <= 4
	for _, label := range labels {
		if !dnsLabel.MatchString(label) {
			return false
		}
		numeric = numeric && ipPart.MatchString(label)
	}
	return !numeric
}

func requestKey(s string) (string, bool) {
	if len(s) > 2048 || !strings.HasPrefix(s, "https://") || strings.ContainsAny(s, "\\\"<>^`{}|") ||
		strings.IndexFunc(s, unicode.IsSpace) >= 0 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil || !validHost(u.Host) {
		return "", false
	}
	// Parse checks escapes in the path and fragment but leaves the query raw.
	if _, err := url.PathUnescape(u.RawQuery); err != nil {
		return "", false
	}

	// Only the fragment is excluded. Never reserialize the parsed URL.
	request, _, _ := strings.Cut(s, "#")
	sum := sha256.Sum256([]byte(request))
	return hex.EncodeToString(sum[:]), true
}

func project(entries []entry) (result, bool) {
	out := result{Schema: "request_identity_result/v1", Entries: make([]keyed, 0, len(entries))}
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !validID.MatchString(e.id) || seen[e.id] {
			return result{}, false
		}
		seen[e.id] = true
		key, ok := requestKey(e.url)
		if !ok {
			return result{}, false
		}
		out.Entries = append(out.Entries, keyed{ID: e.id, Key: key})
	}
	slices.SortFunc(out.Entries, func(a, b keyed) int { return cmp.Compare(a.ID, b.ID) })
	return out, true
}
