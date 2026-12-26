package permission

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

var (
	token    = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")
	code     = regexp.MustCompile("^[A-Z]{2}$")
	invalid  = fail("invalid_request", "expected an archive permission entry with a case, dated document, project, label and references")
	conflict = fail("permission_conflict", "permission history or evidence conflicts with this revision")
	mismatch = fail("digest_mismatch", "permission evidence differs from its SHA-256 pin")
	badUse   = fail("invalid_request", "specify one project, channel, territory, commercial use, edits, appearance count and release date")
)

func today() string { return time.Now().UTC().Format(time.DateOnly) }
func day(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil && s >= "0001-01-01"
}
func text(s string, max int) bool {
	if strings.TrimSpace(s) != s || s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return false
		}
	}
	return true
}
func set(ss []string, max int, valid func(string) bool) bool {
	if len(ss) < 1 || len(ss) > max {
		return false
	}
	for i, s := range ss {
		if !valid(s) || slices.Contains(ss[:i], s) {
			return false
		}
	}
	return true
}
func territory(s string) bool { return s == "worldwide" || code.MatchString(s) }
func mode(s string) bool      { return s == "commercial" || s == "noncommercial" }
func channel(s string) bool {
	return slices.Contains([]string{"online", "screening", "broadcast", "print", "exhibition", "internal"}, s)
}
func edit(s string) bool {
	return slices.Contains([]string{"unchanged", "crop", "pan_zoom", "overlay", "color", "resize"}, s)
}
func validUse(u Use) bool {
	return text(u.Project, 160) && channel(u.Channel) && territory(u.Territory) && mode(u.Commercial) && set(u.Edits, 6, edit) &&
		(!slices.Contains(u.Edits, "unchanged") || len(u.Edits) == 1) && u.Appearances > 0 && u.Appearances <= 10000 && day(u.Release)
}
func (e Entry) validate(now string) error {
	digest := snapshot.DigestPattern.MatchString
	if !token.MatchString(e.CaseID) || !token.MatchString(e.Key) || !text(e.Archive, 120) || !text(e.Project, 160) ||
		!set(e.References, 16, func(v string) bool { return text(v, 96) }) || !day(e.Date) || e.Date > now || !digest(e.DocumentSHA) ||
		e.OriginalID != "" && !digest(e.OriginalID) || e.PreviousID != "" && !digest(e.PreviousID) {
		return invalid
	}
	switch e.Status {
	case "draft", "submitted", "denied", "revoked":
		if e.Grant != nil || e.ImageSHA != "" {
			return invalid
		}
	case "granted":
		g := e.Grant
		if g == nil || !g.Reviewed || !slices.Contains(e.References, g.Reference) || !text(g.Title, 200) || !text(g.Credit, 320) || !text(g.Conditions, 640) ||
			!set(g.Channels, 6, channel) || !set(g.Territories, 32, territory) || !set(g.Edits, 6, edit) ||
			!mode(g.Commercial) && g.Commercial != "both" || g.MaxAppearances < 1 || g.MaxAppearances > 10000 ||
			!day(g.From) || g.Until != "perpetual" && (!day(g.Until) || g.Until < g.From) ||
			e.ImageSHA != "" && (!digest(e.ImageSHA) || !g.LocalCopy || e.ImageSHA == e.DocumentSHA) {
			return fail("invalid_request", "a grant needs an operator-verified archive response, exact reference, credit, terms, validity and explicit scope. A JPEG also requires local package permission")
		}
	default:
		return invalid
	}
	return nil
}

// Validate each link, including the first entry. A draft can be followed by
// the response directly if the submission was not separately recorded.
func follows(prev Record, e Entry) bool {
	if prev.ID == "" {
		return e.PreviousID == "" && e.Status != "revoked"
	}
	if prev.ID != e.PreviousID || prev.Project != e.Project || prev.Archive != e.Archive || prev.Key != e.Key || prev.OriginalID != e.OriginalID ||
		e.Date < prev.Date || !slices.Equal(prev.References, e.References) {
		return false
	}
	switch prev.Status {
	case "draft":
		return e.Status != "revoked"
	case "submitted":
		return e.Status == "granted" || e.Status == "denied" || e.Status == "submitted"
	case "granted":
		return e.Status == "revoked" || e.Status == "denied" || e.Status == "granted" && prev.Grant.Reference == e.Grant.Reference
	case "denied", "revoked":
		return e.Status == "granted" || e.Status == "submitted"
	}
	return false
}

func validateHistory(rows []Record, now string) (map[string]Record, error) {
	latest := map[string]Record{}
	docs := map[string]Record{}
	media := map[string]bool{}
	for _, r := range rows {
		if err := r.validate(now); err != nil {
			return nil, err
		}
		// A scan of correspondence must never double as a deliverable.
		if _, isDoc := docs[r.ImageSHA]; isDoc || media[r.DocumentSHA] {
			return nil, conflict
		}
		if r.ImageSHA != "" {
			media[r.ImageSHA] = true
		}
		prev := latest[r.CaseID]
		if !follows(prev, r.Entry) {
			return nil, conflict
		}
		if old, ok := docs[r.DocumentSHA]; ok {
			// A previous application or refusal cannot be re-labeled as an approval.
			// An identical letter may attach a later supplied JPEG without widening scope.
			if old.Status != r.Status || old.CaseID != r.CaseID || r.Status == "granted" &&
				(prev.ID != old.ID || !equalGrant(old.Grant, r.Grant) || old.Date != r.Date || old.ImageSHA != "" || r.ImageSHA == "") {
				return nil, conflict
			}
		}
		docs[r.DocumentSHA] = r
		latest[r.CaseID] = r
	}
	return latest, nil
}
func equalGrant(a, b *Grant) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func dimensions(data []byte) (int, int, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err == nil && cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 12000 && cfg.Height <= 12000 && cfg.Width*cfg.Height <= 24000000 {
		if _, err = jpeg.Decode(bytes.NewReader(data)); err == nil {
			return cfg.Width, cfg.Height, nil
		}
	}
	return 0, 0, fail("invalid_image", "expected an intact JPEG within 24 megapixels and 12000 pixels per side")
}

// Register is called only by the offline operator CLI. Never accept file
// paths or documents through the MCP server.
func Register(ctx context.Context, root, document, image string, in io.Reader) (Decision, error) {
	var e Entry
	raw, err := io.ReadAll(io.LimitReader(in, 8193))
	if err != nil || len(raw) > 8192 || !utf8.Valid(raw) || !jsoncheck.UniqueJSON(raw) {
		return Decision{}, invalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&e) != nil || d.Decode(&struct{}{}) != io.EOF || document == "" || (e.ImageSHA != "") != (image != "") {
		return Decision{}, invalid
	}
	// Reject alternate spellings of fields that could shadow a decision flag.
	if !knownFields(raw, e) {
		return Decision{}, invalid
	}
	now := today()
	if err = e.validate(now); err != nil {
		return Decision{}, err
	}
	if err = ctx.Err(); err != nil {
		return Decision{}, err
	}
	if e.OriginalID != "" && e.PreviousID == "" {
		p, err := archiveimage.Read(ctx, root, e.OriginalID)
		if err != nil {
			return Decision{}, err
		}
		if p.Image != nil || len(p.Rows) != 1 || p.Rows[0].Eligible || p.Archive != "commons" && p.PublisherTotal != nil {
			return Decision{}, fail("invalid_request", "original_capture_id must point to a rejected single-record archive description")
		}
	}
	doc, err := localFile(document, maxDoc)
	if err != nil {
		return Decision{}, err
	}
	if len(bytes.TrimSpace(doc)) == 0 || snapshot.Hash(doc) != e.DocumentSHA {
		return Decision{}, mismatch
	}
	var media []byte
	if image != "" {
		media, err = localFile(image, maxImage)
		if err != nil {
			return Decision{}, err
		}
		if snapshot.Hash(media) != e.ImageSHA {
			return Decision{}, mismatch
		}
		if _, _, err = dimensions(media); err != nil {
			return Decision{}, err
		}
	}
	id := entryID(e)
	stored, err := appendRecord(ctx, root, Record{Entry: e}, doc, media)
	if err != nil {
		return Decision{}, err
	}
	if stored != id {
		return Decision{}, mismatch
	}
	return evaluate(ctx, root, Check{ID: id})
}
func entryID(e Entry) string { b, _ := json.Marshal(e); return snapshot.Hash(b) }
func knownFields(raw []byte, e Entry) bool {
	canonical, _ := json.Marshal(e)
	var a, b map[string]json.RawMessage
	if json.Unmarshal(raw, &a) != nil || json.Unmarshal(canonical, &b) != nil {
		return false
	}
	for k := range a {
		if b[k] == nil {
			return false
		}
	}
	if e.Grant != nil {
		var x, y map[string]json.RawMessage
		if json.Unmarshal(a["grant"], &x) != nil || json.Unmarshal(b["grant"], &y) != nil {
			return false
		}
		for k := range x {
			if y[k] == nil {
				return false
			}
		}
		if x["local_package_allowed"] == nil || string(x["local_package_allowed"]) == "null" {
			return false
		}
	}
	return true
}
