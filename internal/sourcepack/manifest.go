package sourcepack

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/orthophoto"
	"github.com/xyzzylabs/civic-data-mcp/internal/permission"
)

// Embed the same verified evidence as read_archive_image and orthophoto
// replay, replacing store paths with relative, digest-derived ZIP paths.
type evidence struct {
	Item
	Excluded *archiveimage.Page  `json:"excluded_archive_image,omitempty"`
	Image    *archiveimage.Page  `json:"archive_image,omitempty"`
	Ortho    *orthophoto.Receipt `json:"orthophoto,omitempty"`
}

type manifest struct {
	Schema string     `json:"schema"`
	Items  []evidence `json:"items"`
	Note   string     `json:"note"`
}

func inspect(ctx context.Context, root string, p Pin) (evidence, error) {
	e := evidence{Item: Item{Pin: p, Status: "included"}}
	switch p.Kind {
	case "missing":
		e.Status, e.Reason = "missing", "No saved capture selected."
		return e, nil
	case "orthophoto":
		r, err := orthophoto.Read(ctx, root, p.ID)
		if err != nil {
			return evidence{}, err
		}
		e.RecordURL, e.SHA, e.License = r.RecordURL, r.SHA256, r.License
		e.Asset = "assets/" + e.SHA + ".jpg"
		e.Ortho = &r
	case "archive_image":
		page, err := archiveimage.Read(ctx, root, p.ID)
		if err != nil {
			return evidence{}, err
		}
		e.Image = &page
		if len(page.Rows) == 1 {
			e.RecordURL = page.Rows[0].RecordURL
		}
		if page.Image == nil {
			e.Status, e.Reason = "metadata_only", "A saved description is not an image capture."
			if len(page.Rows) != 1 {
				// A search page can contain descriptions unrelated to this
				// request. Retain the page URL and digest, not its contents.
				page.Rows = []archiveimage.Record{}
				e.Reason = "No single record selected from this saved page."
			} else if !page.Rows[0].Eligible && page.Rows[0].Review != "" {
				e.Status, e.Reason = "rights_review_required", page.Rows[0].Review
			}
			return e, nil
		}
		if len(page.Rows) != 1 || !page.Rows[0].Eligible || page.Rows[0].License == "" {
			return evidence{}, changed
		}
		e.SHA, e.License = page.Image.SHA, page.Rows[0].License
		e.Asset = "assets/" + e.SHA + ".jpg"
	default:
		return evidence{}, invalid
	}
	return e, nil
}

func prepare(ctx context.Context, root string, q Request) (manifest, Result, error) {
	pins, err := q.pins()
	if err != nil {
		return manifest{}, Result{}, err
	}
	out := Result{Note: note}
	m := manifest{Schema: schema, Note: note}
	// Several labels can use the same image. Decode each distinct pin
	// once, but preserve each requested credit and unresolved label.
	type capture struct{ kind, id string }
	cache := map[capture]evidence{}
	lookup := func(p Pin) (evidence, error) {
		key := capture{p.Kind, p.ID}
		e, ok := cache[key]
		if !ok {
			v, err := inspect(ctx, root, p)
			if err != nil {
				return evidence{}, err
			}
			e = v
			cache[key] = e
		}
		e.Key = p.Key
		return e, nil
	}
	choices := map[string]Replacement{}
	for _, r := range q.Replacements {
		choices[r.Key] = r
	}
	direct := map[string]permission.Selection{}
	for _, v := range q.Permissions {
		direct[v.Key] = v
	}
	directAssets := map[string]bool{}
	var pages []archiveimage.Page
	licenses := map[string]string{}
	var payload, metadata int
	for _, p := range pins {
		if err := ctx.Err(); err != nil {
			return manifest{}, Result{}, err
		}
		var e evidence
		if selection, ok := direct[p.Key]; ok {
			var original string
			if p.Kind == "archive_image" {
				old, err := lookup(p)
				if err != nil {
					return manifest{}, Result{}, err
				}
				if old.Status != "rights_review_required" || old.Image == nil || len(old.Image.Rows) != 1 || old.Image.Archive != "commons" && old.Image.PublisherTotal != nil {
					return manifest{}, Result{}, invalid
				}
				original = p.ID
				e.Excluded = old.Image
				out.Replaced++
			}
			proof, err := permission.Verify(ctx, root, selection, original)
			if err != nil {
				return manifest{}, Result{}, err
			}
			e.Item = Item{Pin: Pin{p.Key, "permission_image", proof.ID}, Status: "included", Asset: "assets/" + proof.SHA + ".jpg", SHA: proof.SHA, Direct: &proof}
			if _, ok := licenses[proof.SHA]; ok {
				return manifest{}, Result{}, fail("rights_conflict", "a directly permitted file can fill only one label")
			}
			directAssets[proof.SHA] = true
			out.Direct++
		} else {
			e, err = lookup(p)
			if err == nil && directAssets[e.SHA] {
				return manifest{}, Result{}, fail("rights_conflict", "an archive delivery duplicates another asset")
			}
		}
		if err != nil {
			return manifest{}, Result{}, err
		}
		if choice, ok := choices[p.Key]; ok {
			selected, err := lookup(Pin{p.Key, "archive_image", choice.ImageID})
			if err != nil {
				return manifest{}, Result{}, err
			}
			updated, err := withReplacement(e, selected, choice)
			if err != nil {
				return manifest{}, Result{}, err
			}
			e = updated
			out.Replaced++
		}
		if e.Status != "included" {
			if !q.Partial {
				return manifest{}, Result{}, fail(e.Status, "cannot include "+p.Key+" without an eligible saved image")
			}
			out.Unresolved++
		} else {
			out.Included++
			tag := e.License
			var size int
			if e.Direct != nil {
				size = e.Direct.Bytes
				tag = "direct_permission"
			} else if e.Image != nil {
				pages = append(pages, *e.Image)
				size = e.Image.Image.Bytes
			} else {
				size = e.Ortho.Bytes
				// Canonicalize the WMS URL for comparisons with archive license tags.
				if tag == "https://creativecommons.org/licenses/by/4.0/" {
					tag = "CC-BY-4.0"
				}
			}
			if prev, seen := licenses[e.SHA]; seen {
				if prev != tag {
					return manifest{}, Result{}, fail("rights_conflict", "different licenses for identical image bytes")
				}
			} else {
				licenses[e.SHA] = tag
				payload += size
			}
		}
		raw, err := json.Marshal(e)
		metadata += len(raw)
		if err != nil || metadata > maxManifest || payload > maxZIP {
			return manifest{}, Result{}, tooLarge
		}
		out.Items = append(out.Items, e.Item)
		m.Items = append(m.Items, e)
	}
	if len(licenses) == 0 {
		return manifest{}, Result{}, fail("no_eligible_assets", "at least one eligible saved file is required")
	}
	if len(pages) > 0 {
		if err := archiveimage.CheckRights(ctx, root, pages); err != nil {
			return manifest{}, Result{}, err
		}
	}
	out.Assets, out.Complete = len(licenses), out.Unresolved == 0
	return m, out, nil
}

// Publisher strings are data. Preserve their full values in JSON but keep
// credits single-line even with embedded control or bidi characters.
func line(v string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return ' '
		}
		return r
	}, v)), " ")
}

func (m manifest) credits() []byte {
	var b strings.Builder
	fmt.Fprintln(&b, "Source credits")
	fmt.Fprintln(&b, note)
	fmt.Fprintln(&b, "Files are byte copies of the saved captures. See manifest.json for full evidence and any unresolved labels.")
	for _, v := range m.Items {
		if v.Status != "included" {
			continue
		}
		fmt.Fprintf(&b, "\n[%s] %s\n", v.Key, v.Asset)
		field := func(label, value string) {
			if value != "" {
				fmt.Fprintf(&b, "%s: %s\n", label, line(value))
			}
		}
		if d := v.Replacement; d != nil {
			field("Replacement chosen by operator", d.Rationale)
			field("Excluded original", d.OriginalArchive+"/"+d.OriginalIdentifier)
			field("Excluded record", d.OriginalRecordURL)
			field("Excluded metadata capture", d.OriginalID)
			field("Exclusion status", d.OriginalStatus)
			field("Exclusion reason", d.OriginalReason)
			field("Replacement capture", d.ImageID)
		}
		field("Record", v.RecordURL)
		field("License or mark", v.License)
		if d := v.Direct; d != nil {
			field("Rights basis", "Direct written permission for this project only. No public license.")
			field("Archive", d.Archive)
			field("Reference", d.Grant.Reference)
			field("Title", d.Grant.Title)
			field("Credit", d.Grant.Credit)
			field("Conditions", d.Grant.Conditions)
			field("Project", d.Use.Project)
			field("Use", fmt.Sprintf("%s, %s, %s, %s, %d appearance(s), %s", d.Use.Channel, d.Use.Territory, d.Use.Commercial, strings.Join(d.Use.Edits, ", "), d.Use.Appearances, d.Use.Release))
			field("Authority document date", d.Date)
			field("Document SHA-256", d.DocumentSHA)
			field("Validity", d.Grant.From+" to "+d.Grant.Until)
			field("Excluded original metadata", d.OriginalID)
			if v.Excluded != nil {
				field("Excluded record", v.Excluded.Rows[0].RecordURL)
			}
		} else if v.Image != nil {
			p := v.Image
			r := p.Rows[0]
			field("Archive", p.Archive)
			field("Title", r.Title)
			field("Author", r.Author)
			field("Contributors", r.Contributors)
			field("Attribution", r.Attribution)
			field("Rights", strings.Join(r.Rights, " | "))
			field("Work date", r.WorkDate)
			field("Source date statement", r.DateStatement)
			field("File upload", r.Uploaded)
			field("Metadata", p.MetadataURL)
			field("Metadata access", p.AccessDate)
			field("Metadata SHA-256", p.SHA)
			field("Original", r.Original)
			field("Captured URL", p.Image.URL)
			field("Access", p.Image.AccessDate)
			field("Origin", p.Image.Source)
		} else {
			r := v.Ortho
			field("Attribution", r.Attribution)
			field("Terms", r.Terms)
			field("Layer", r.Layer)
			field("Epoch", r.Epoch)
			fmt.Fprintf(&b, "Mosaic: %t\nArea: %s %v\n", r.Mosaic, r.CRS, r.BBox)
			field("Captured URL", r.URL)
			field("Access", r.AccessDate)
			field("Origin", r.Origin)
		}
		field("SHA-256", v.SHA)
		field("Capture", v.ID)
	}
	return []byte(b.String())
}
