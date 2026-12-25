package catalog

import (
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Dataset supplies optional display metadata and query terms. Parser identity
// and permission to acquire a release are never derived from these strings.
type Dataset struct {
	ID               string              `json:"dataset_id"`
	Name             string              `json:"original_name"`
	Title            string              `json:"original_title"`
	Publisher        string              `json:"publisher"`
	PublisherAliases []string            `json:"publisher_aliases,omitempty"`
	URL              string              `json:"metadata_url"`
	AccessDate       string              `json:"access_date"`
	Aliases          map[string][]string `json:"aliases,omitempty"`
}

var catalogID = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{0,95}$")

func validText(s string, limit int) bool {
	return s != "" && len(s) <= limit && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validTerms(terms []string) bool {
	seen := map[string]bool{}
	if len(terms) > 64 {
		return false
	}
	for _, term := range terms {
		if !validText(term, 256) || normalize(term) == "" || seen[term] {
			return false
		}
		seen[term] = true
	}
	return true
}

func language(s string) bool { return s == "en" || s == "es" || s == "ca" || s == "ru" }

// Validate rejects duplicate IDs, unsafe metadata links and unbounded terms.
func Validate(ds []Dataset) error {
	invalid := &snapshot.Error{Code: "invalid_pack", Message: "invalid or conflicting catalog metadata"}
	if len(ds) > 256 {
		return invalid
	}
	seen := map[string]bool{}
	for _, d := range ds {
		if seen[d.ID] || !catalogID.MatchString(d.ID) || !validText(d.Name, 256) || !validText(d.Title, 1024) || !validText(d.Publisher, 160) || !validTerms(d.PublisherAliases) {
			return invalid
		}
		seen[d.ID] = true
		if p := PublisherFor(d.ID); p != "" && d.Publisher != p {
			return invalid
		}
		u, err := url.Parse(d.URL)
		if err != nil || !validText(d.URL, 4096) || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Port() != "" || u.Fragment != "" || strings.ContainsAny(d.URL, " \\") {
			return invalid
		}
		if _, err := time.Parse(time.DateOnly, d.AccessDate); err != nil {
			return invalid
		}
		for lang, terms := range d.Aliases {
			if !language(lang) || len(terms) == 0 || !validTerms(terms) {
				return invalid
			}
		}
	}
	return nil
}

type registry struct {
	datasets    []Dataset
	cityAliases map[string]string
}

var active atomic.Pointer[registry]

// Install publishes an immutable catalog once, before a provider serves
// requests. The empty selection has no searchable metadata-only entries.
func Install(entries []Dataset, cityAliases map[string]string) error {
	if err := Validate(entries); err != nil {
		return err
	}
	copyOf := slices.Clone(entries)
	for i, d := range entries {
		copyOf[i].PublisherAliases = slices.Clone(d.PublisherAliases)
		copyOf[i].Aliases = make(map[string][]string, len(d.Aliases))
		for lang, terms := range d.Aliases {
			copyOf[i].Aliases[lang] = slices.Clone(terms)
		}
	}
	if !active.CompareAndSwap(nil, &registry{datasets: copyOf, cityAliases: maps.Clone(cityAliases)}) {
		return &snapshot.Error{Code: "invalid_pack", Message: "regional catalog already configured"}
	}
	return nil
}

func configured() []Dataset {
	if d := active.Load(); d != nil {
		return d.datasets
	}
	return nil
}

func (d Dataset) accepts(filter string) bool {
	if filter == "" || normalize(d.Publisher) == filter {
		return true
	}
	for _, a := range d.PublisherAliases {
		if normalize(a) == filter {
			return true
		}
	}
	return false
}

// A local snapshot remains discoverable by ID or original filename even if
// the operator omits its regional metadata. No alias or title is invented.
func localMetadata(m snapshot.Manifest) Dataset {
	return Dataset{ID: m.DatasetID, Name: m.Input.File, Publisher: m.Publisher, AccessDate: m.AccessDate, URL: m.Input.Catalogue}
}

func withLocal(config []Dataset, snaps []snapshot.Snapshot, query, month string) []Dataset {
	known := make(map[string]bool, len(config))
	for _, d := range config {
		known[d.ID] = true
	}
	out := slices.Clip(config)
	for _, snap := range snaps {
		m := snap.Source
		if known[m.DatasetID] || m.Profile != nil || m.Input.Synthetic || m.DatasetID == "" || m.Publisher == "" {
			continue
		}
		if pub := PublisherFor(m.DatasetID); pub == "" || pub != m.Publisher {
			continue
		}
		if month != "" && month != m.DeclaredMonth || query != normalize(m.DatasetID) && query != normalize(m.Input.File) {
			continue
		}
		entry := localMetadata(m)
		if query == normalize(m.DatasetID) {
			entry.Name = m.DatasetID
		}
		out = append(out, entry)
		known[m.DatasetID] = true
	}
	return out
}
