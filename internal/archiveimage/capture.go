package archiveimage

import (
	"bytes"
	"context"
	"crypto/sha1" // Commons publishes a secondary SHA-1 file checksum.
	"encoding/hex"
	"encoding/json"
	"image/jpeg"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func (q Capture) validate() error {
	if !validID(q.Archive, q.Identifier) || q.Width != 0 && (q.Archive == "commons" || q.Width < 64 || q.Width > 4096) || q.SHA != "" && !snapshot.DigestPattern.MatchString(q.SHA) || q.Metadata != "" && !snapshot.DigestPattern.MatchString(q.Metadata) {
		return invalid("expected public image identifier and optional IIIF width 64 to 4096 or SHA-256 pins")
	}
	return nil
}

func dimensions(q Capture, r Record) (int, int, error) {
	const edge = 100000
	if r.Width <= 0 || r.Height <= 0 || r.Width > edge || r.Height > edge {
		return 0, 0, bad()
	}
	w, h := r.Width, r.Height
	if q.Width != 0 {
		w = q.Width
		h = int((int64(w)*int64(r.Height) + int64(r.Width)/2) / int64(r.Width))
	}
	if w > 12000 || h <= 0 || h > 12000 || w*h > 24000000 {
		return 0, 0, fail("budget_exceeded", "image exceeds 24 MP or 12000 pixels per side. Request a smaller IIIF width")
	}
	return w, h, nil
}

func resolve(ctx context.Context, root string, q Capture) (Page, error) {
	if err := q.validate(); err != nil {
		return Page{}, err
	}
	if q.Metadata == "" {
		return Page{}, invalid("metadata_capture_id is required")
	}
	p, err := replay(ctx, root, q.Metadata, true)
	if err != nil {
		return Page{}, err
	}
	return selectRecord(p, q)
}

func selectRecord(p Page, q Capture) (Page, error) {
	if p.Archive != q.Archive {
		return Page{}, invalid("metadata archive differs from request")
	}
	var rows []Record
	for _, r := range p.Rows {
		if r.Identifier == q.Identifier || q.Archive == "commons" && normalize(r.Identifier) == normalize(q.Identifier) {
			rows = append(rows, r)
		}
	}
	if len(rows) != 1 {
		return Page{}, invalid("identifier must occur once in the pinned metadata")
	}
	p.Rows = rows
	p.Next = 0
	p.PublisherTotal = nil
	r := rows[0]
	if !r.Eligible {
		return Page{}, fail("rights_review_required", "no approved still image. Inspect rights and the original record with search_archive_images")
	}
	if _, _, err := dimensions(q, r); err != nil {
		return Page{}, err
	}
	p.RequestedURL = r.Original
	if q.Width != 0 {
		p.RequestedURL = strings.Replace(r.Original, "/full/full/0/", "/full/"+strconv.Itoa(q.Width)+",/0/", 1)
	}
	return p, nil
}

func inspect(q Capture, p Page, b []byte, date string, imported bool) (Image, error) {
	r := p.Rows[0]
	sha := snapshot.Hash(b)
	if q.SHA != "" && q.SHA != sha {
		return Image{}, fail("digest_mismatch", "archive image differs from the requested SHA-256")
	}
	if q.Archive == "commons" {
		checksum := sha1.Sum(b)
		if r.Bytes != len(b) || r.PublisherSHA1 == "" || hex.EncodeToString(checksum[:]) != r.PublisherSHA1 {
			return Image{}, fail("digest_mismatch", "file differs from the Commons revision")
		}
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return Image{}, bad()
	}
	w, h, err := dimensions(q, r)
	if err != nil {
		return Image{}, err
	}
	if c.Width != w || (c.Height != h && (q.Width == 0 || c.Height < h-1 || c.Height > h+1)) || c.Height > 12000 || c.Width*c.Height > 24000000 {
		return Image{}, fail("invalid_image", "JPEG dimensions do not match the record or requested size")
	}
	if _, err := jpeg.Decode(bytes.NewReader(b)); err != nil {
		return Image{}, fail("invalid_image", "incomplete JPEG")
	}
	origin := "publisher_download"
	if imported {
		origin = "operator_pinned_import"
	}
	return Image{URL: p.RequestedURL, Path: filepath.Join(folder, sha+".jpg"), SHA: sha, AccessDate: date, Bytes: len(b), Width: c.Width, Height: c.Height, Source: origin}, nil
}

func install(ctx context.Context, root string, q Capture, p Page, b []byte, access string, imported bool) (Page, error) {
	im, err := inspect(q, p, b, access, imported)
	if err != nil {
		return Page{}, err
	}
	if err = ctx.Err(); err != nil {
		return Page{}, err
	}
	q.SHA = im.SHA
	if _, err = write(root, ".jpg", b); err != nil {
		return Page{}, err
	}
	return save(ctx, root, entry{Schema: version, File: &q, Access: access, Imported: imported})
}

// Only new acquisitions must pass the current local statements. Replay of a
// historical receipt remains possible even after a conflicting revision.
func resolveForCapture(ctx context.Context, root string, q Capture) (Page, error) {
	p, err := resolve(ctx, root, q)
	if err != nil {
		return Page{}, err
	}
	pages, err := inventory(ctx, root, false)
	if err != nil {
		return Page{}, err
	}
	pin := p
	if q.SHA != "" {
		pin.Image = &Image{SHA: q.SHA}
	}
	if Conflicts(append(pages, pin))[p.Archive+"/"+p.Rows[0].Identifier] {
		return Page{}, fail("rights_conflict", "competing saved statements require review before acquisition")
	}
	return p, ctx.Err()
}

func capture(ctx context.Context, root string, q Capture) (Page, error) {
	if err := q.validate(); err != nil {
		return Page{}, err
	}
	if q.Metadata == "" {
		p, err := search(ctx, root, Search{Archive: q.Archive, Identifier: q.Identifier, DryRun: q.DryRun})
		if err != nil || q.DryRun {
			return p, err
		}
		q.Metadata = p.ID
	}
	p, err := resolveForCapture(ctx, root, q)
	if err != nil {
		return Page{}, err
	}
	if q.DryRun {
		p.DryRun = true
		p.ID = ""
		return p, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	b, err := fetch(ctx, p.RequestedURL, imageLimit)
	if err != nil {
		return Page{}, err
	}
	return install(ctx, root, q, p, b, today(), false)
}

// Import is CLI only. Validate publisher rights, dimensions and the
// operator-supplied digest before installing a previously retrieved JPEG.
func Import(ctx context.Context, root, path string, in io.Reader) (Page, error) {
	var q struct {
		Capture
		Access string `json:"access_date"`
	}
	raw, err := io.ReadAll(io.LimitReader(in, 4097))
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err != nil || len(raw) > 4096 || !jsoncheck.UniqueJSON(raw) || d.Decode(&q) != nil || q.DryRun || !day(q.Access) || q.SHA == "" || q.Metadata == "" {
		return Page{}, invalid("expected pinned metadata_capture_id, archive, identifier, sha256 and access_date")
	}
	p, err := resolveForCapture(ctx, root, q.Capture)
	if err != nil {
		return Page{}, err
	}
	b, err := readRegular(path, imageLimit)
	if err != nil {
		return Page{}, err
	}
	return install(ctx, root, q.Capture, p, b, q.Access, true)
}
