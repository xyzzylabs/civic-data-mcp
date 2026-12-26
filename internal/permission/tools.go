package permission

import (
	"context"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

type Filter struct {
	CaseID     string `json:"case_id,omitempty"`
	Key        string `json:"key,omitempty"`
	OriginalID string `json:"original_capture_id,omitempty"`
	Archive    string `json:"archive,omitempty"`
	Project    string `json:"project,omitempty"`
	Status     string `json:"effective_status,omitempty"`
	History    bool   `json:"history,omitempty" jsonschema:"Also show previous revisions. Newest first."`
	Offset     int    `json:"offset,omitempty"`
	Limit      int    `json:"limit,omitempty"`
}
type Summary struct {
	Record Record `json:"record"`
	State  string `json:"effective_status"`
}
type Page struct {
	Rows  []Summary `json:"rows"`
	Total int       `json:"total"`
	Next  int       `json:"next_offset,omitempty"`
	Date  string    `json:"checked_on"`
	Note  string    `json:"note"`
}

func state(r Record, last, now string) string {
	if last != r.ID {
		return "superseded"
	}
	if r.Status != "granted" {
		return r.Status
	}
	if now < r.Grant.From {
		return "not_yet_valid"
	}
	if r.Grant.Until != "perpetual" && now > r.Grant.Until {
		return "expired"
	}
	return "granted"
}

func list(ctx context.Context, root string, q Filter) (Page, error) {
	if q.Limit == 0 {
		q.Limit = 10
	}
	entries, err := records(ctx, root)
	if err != nil {
		return Page{}, err
	}
	now := today()
	latest, err := validateHistory(entries, now)
	if err != nil {
		return Page{}, err
	}
	out := Page{Rows: []Summary{}, Date: now, Note: note}
	for i := len(entries) - 1; i >= 0; i-- {
		r := entries[i]
		effective := state(r, latest[r.CaseID].ID, now)
		if effective == "superseded" && !q.History || q.Status != "" && effective != q.Status ||
			q.CaseID != "" && r.CaseID != q.CaseID || q.Archive != "" && !strings.EqualFold(q.Archive, r.Archive) ||
			q.Key != "" && r.Key != q.Key || q.Project != "" && r.Project != q.Project || q.OriginalID != "" && r.OriginalID != q.OriginalID {
			continue
		}
		out.Total++
		if out.Total > q.Offset && len(out.Rows) < q.Limit {
			out.Rows = append(out.Rows, Summary{r, effective})
		}
	}
	if q.Offset+len(out.Rows) < out.Total {
		out.Next = q.Offset + len(out.Rows)
	}
	return out, ctx.Err()
}

func assess(r Record, last, now string, u *Use) Decision {
	d := Decision{Record: r, Latest: last, State: state(r, last, now), Date: now, Reasons: []string{}, Note: note}
	if d.State != "granted" {
		d.Reasons = append(d.Reasons, d.State)
		return d
	}
	if u == nil {
		d.Reasons = append(d.Reasons, "use_required")
		return d
	}
	g := r.Grant
	for _, c := range []struct {
		ok     bool
		reason string
	}{
		{u.Project == r.Project, "project_mismatch"},
		{slices.Contains(g.Channels, u.Channel), "channel_mismatch"},
		{slices.Contains(g.Territories, "worldwide") || slices.Contains(g.Territories, u.Territory), "territory_mismatch"},
		{g.Commercial == "both" || g.Commercial == u.Commercial, "commercial_mismatch"},
		{u.Appearances <= g.MaxAppearances, "appearance_limit"},
		{u.Release >= g.From && (g.Until == "perpetual" || u.Release <= g.Until), "outside_validity"},
	} {
		if !c.ok {
			d.Reasons = append(d.Reasons, c.reason)
		}
	}
	for _, v := range u.Edits {
		if !slices.Contains(g.Edits, v) {
			d.Reasons = append(d.Reasons, "edit_mismatch")
			break
		}
	}
	d.Matches = len(d.Reasons) == 0
	if !g.LocalCopy {
		d.Reasons = append(d.Reasons, "local_copy_not_allowed")
	}
	if r.ImageSHA == "" {
		d.Reasons = append(d.Reasons, "no_delivered_image")
	}
	d.Packageable = len(d.Reasons) == 0
	return d
}

func evaluate(ctx context.Context, root string, q Check) (Decision, error) {
	if q.Use != nil && !validUse(*q.Use) {
		return Decision{}, badUse
	}
	entries, err := records(ctx, root)
	if err != nil {
		return Decision{}, err
	}
	now := today()
	latest, err := validateHistory(entries, now)
	if err != nil {
		return Decision{}, err
	}
	for _, r := range entries {
		if q.ID != r.ID {
			continue
		}
		d := assess(r, latest[r.CaseID].ID, now, q.Use)
		if r.ImageSHA != "" {
			b, err := imageBytes(root, r.ImageSHA)
			if err != nil {
				return Decision{}, err
			}
			if _, _, err = dimensions(b); err != nil {
				return Decision{}, err
			}
		}
		return d, ctx.Err()
	}
	return Decision{}, fail("permission_not_found", "no such private permission record")
}

// Proof excludes correspondence, file paths and private request metadata.
// Package replay reruns the current checks, including expiry and revocation.
type Proof struct {
	Selection
	Archive     string `json:"archive"`
	CaseID      string `json:"case_id"`
	OriginalID  string `json:"original_capture_id,omitempty"`
	DocumentSHA string `json:"document_sha256"`
	Date        string `json:"document_date"`
	Grant       Grant  `json:"grant"`
	SHA         string `json:"image_sha256"`
	Bytes       int    `json:"bytes"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
}

func Verify(ctx context.Context, root string, q Selection, original string) (Proof, error) {
	d, err := evaluate(ctx, root, Check{ID: q.ID, Use: &q.Use})
	if err != nil {
		return Proof{}, err
	}
	r := d.Record
	if !d.Packageable || r.Key != q.Key || r.OriginalID != original {
		return Proof{}, fail("permission_required", "check the current permission, use, label, original pin and delivered JPEG")
	}
	b, err := imageBytes(root, r.ImageSHA)
	if err != nil {
		return Proof{}, err
	}
	w, h, err := dimensions(b)
	if err != nil {
		return Proof{}, err
	}
	return Proof{Selection: q, Archive: r.Archive, CaseID: r.CaseID, OriginalID: r.OriginalID, DocumentSHA: r.DocumentSHA, Date: r.Date, Grant: *r.Grant, SHA: r.ImageSHA, Bytes: len(b), Width: w, Height: h}, ctx.Err()
}
func VerifiedBytes(root string, p Proof) ([]byte, error) {
	return imageBytes(root, p.SHA)
}

func UseRules(u *jsonschema.Schema) {
	min, max := 1.0, 10000.0
	p := u.Properties
	p["channel"].Enum = []any{"online", "screening", "broadcast", "print", "exhibition", "internal"}
	p["commercial"].Enum = []any{"commercial", "noncommercial"}
	p["territory"].Pattern = "^(worldwide|[A-Z]{2})$"
	p["release_on"].Pattern = "^[0-9]{4}-[0-9]{2}-[0-9]{2}$"
	p["appearances"].Minimum, p["appearances"].Maximum = &min, &max
	one, six := 1, 6
	a := p["edits"]
	a.Type, a.Types, a.MinItems, a.MaxItems, a.UniqueItems = "array", nil, &one, &six, true
	a.Items.Enum = []any{"unchanged", "crop", "pan_zoom", "overlay", "color", "resize"}
}

func Tools() []module.Tool {
	return []module.Tool{
		contracts.Contextual("list_archive_permissions", "List private archive permission cases or history by project, archive, label or original capture. No document text, file access or submission.", list, func(_ string, s *jsonschema.Schema) {
			p := s.Properties
			for _, k := range []string{"case_id", "key"} {
				p[k].Pattern = token.String()
			}
			p["original_capture_id"].Pattern = snapshot.DigestPattern.String()
			p["effective_status"].Enum = []any{"draft", "submitted", "denied", "revoked", "superseded", "granted", "not_yet_valid", "expired"}
			lo, hi := 0.0, 512.0
			p["offset"].Minimum, p["offset"].Maximum = &lo, &hi
		}),
		contracts.Contextual("check_archive_permission", "Verify a recorded archive decision and optionally match one planned use. A draft cannot authorize an image. Local checks do not authenticate a signature.", evaluate, func(_ string, s *jsonschema.Schema) {
			s.Properties["permission_id"].Pattern = snapshot.DigestPattern.String()
			UseRules(s.Properties["use"])
		}),
	}
}

// Link is a short local cross-reference. Never send it to a publisher.
type Link struct {
	ID      string `json:"permission_id"`
	CaseID  string `json:"case_id"`
	Key     string `json:"key"`
	Archive string `json:"archive"`
	State   string `json:"effective_status"`
}

func Related(ctx context.Context, root string) (map[string][]Link, error) {
	entries, err := records(ctx, root)
	if err != nil {
		return nil, err
	}
	now := today()
	seen := map[string]bool{}
	links := map[string][]Link{}
	for i := len(entries) - 1; i >= 0; i-- {
		r := entries[i]
		if r.OriginalID == "" || seen[r.CaseID] {
			continue
		}
		seen[r.CaseID] = true
		links[r.OriginalID] = append(links[r.OriginalID], Link{r.ID, r.CaseID, r.Key, r.Archive, state(r, r.ID, now)})
	}
	return links, ctx.Err()
}
