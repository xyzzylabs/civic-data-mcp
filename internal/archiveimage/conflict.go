package archiveimage

import (
	"context"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Conflicts flags competing reuse statements, keyed by archive/identifier.
// A catalogue summary without a rights assessment is not a contrary claim.
// A single rejected record is reported by Record.Review, not as a conflict.
func Conflicts(pages []Page) map[string]bool {
	type statement struct{ license, author, credit string }
	groups := map[string][]string{}
	claims := map[string]statement{}
	disagreement := map[string]bool{}
	link := func(key, peer string) {
		groups[key] = append(groups[key], peer)
		groups[peer] = append(groups[peer], key)
	}
	type edition struct{ key, sha, author, credit string }
	details := map[edition]bool{}
	for _, p := range pages {
		if p.Archive == "commons" {
			for _, r := range p.Rows {
				if r.Eligible && r.License == "PDM-1.0" && r.PublisherSHA1 != "" {
					details[edition{normalize(r.Identifier), r.PublisherSHA1, r.Author, r.Attribution}] = true
				}
			}
		}
	}
	for _, p := range pages {
		if (p.Archive == "icgc" || p.Archive == "mdc") && p.PublisherTotal != nil {
			continue
		}
		for _, r := range p.Rows {
			k := p.Archive + "/" + r.Identifier
			if p.Archive == "commons" {
				link(k, "title:"+normalize(r.Identifier))
				// A publisher checksum can tie a refused metadata-only record to
				// another title. It can only trigger review, never authorize use.
				if len(r.PublisherSHA1) == 40 {
					link(k, "commons-sha1:"+r.PublisherSHA1)
				}
			}
			if p.Image != nil && snapshot.DigestPattern.MatchString(p.Image.SHA) {
				link(k, "sha256:"+p.Image.SHA)
			}
			// An incomplete category summary is superseded only by corroborating
			// revision evidence for the same publisher, identity, file and credit.
			if p.Archive == "commons" && r.PDMReview && details[edition{normalize(r.Identifier), r.PublisherSHA1, r.Author, r.Attribution}] {
				continue
			}
			var s statement
			if r.Eligible {
				s.license = r.License
				if strings.HasPrefix(s.license, "CC-BY") || p.Archive == "commons" && s.license == "PDM-1.0" {
					s.author = r.Author
					s.credit = r.Attribution
				}
			}
			if prior, ok := claims[k]; ok && prior != s {
				disagreement[k] = true
			}
			claims[k] = s
		}
	}
	// Traverse each connected component once. A restrictive revision for
	// an alias of an identical file must also hold back the original title.
	seen := map[string]bool{}
	out := map[string]bool{}
	for key, claim := range claims {
		if seen[key] {
			continue
		}
		seen[key] = true
		contested := false
		queue := []string{key}
		for i := 0; i < len(queue); i++ {
			k := queue[i]
			if c, ok := claims[k]; ok && (disagreement[k] || c != claim) {
				contested = true
			}
			for _, peer := range groups[k] {
				if !seen[peer] {
					seen[peer] = true
					queue = append(queue, peer)
				}
			}
		}
		if contested {
			for _, k := range queue {
				if _, ok := claims[k]; ok {
					out[k] = true
				}
			}
		}
	}
	return out
}

// CheckRights checks image captures already verified by Read against local
// publisher records. It does not refresh publisher claims or grant clearance.
func CheckRights(ctx context.Context, root string, pages []Page) error {
	if len(pages) == 0 {
		return ctx.Err()
	}
	inventory, err := inventory(ctx, root, false)
	if err != nil {
		return err
	}
	present := map[string]bool{}
	for _, p := range inventory {
		if p.Image != nil {
			present[p.ID] = true
		}
	}
	conflicts := Conflicts(append(inventory, pages...))
	for _, p := range pages {
		if len(p.Rows) != 1 || p.Image == nil || !p.Rows[0].Eligible || !present[p.ID] {
			return fail("rights_review_required", "expected a saved eligible archive image")
		}
		if conflicts[p.Archive+"/"+p.Rows[0].Identifier] {
			return fail("rights_conflict", "competing saved statements for the same archive record or image require review")
		}
	}
	return ctx.Err()
}
