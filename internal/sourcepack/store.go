package sourcepack

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/orthophoto"
	"github.com/xyzzylabs/civic-data-mcp/internal/permission"
)

const (
	folder     = "source-packages"
	marker     = schema + "\n"
	maxComment = 32 << 10
)

func directory(root string, create bool) (*os.Root, error) {
	path := filepath.Join(root, folder)
	if create && os.MkdirAll(path, 0700) != nil {
		return nil, badStore
	}
	before, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, fail("package_not_found", "source package is missing")
	}
	if err != nil || !before.IsDir() {
		return nil, badStore
	}
	d, err := os.OpenRoot(path)
	if err != nil {
		return nil, badStore
	}
	if after, err := d.Stat("."); err != nil || !os.SameFile(before, after) {
		d.Close()
		return nil, badStore
	}
	return d, nil
}

type limitedWriter struct {
	io.Writer
	written int64
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.written+int64(len(p)) > maxZIP {
		return 0, tooLarge
	}
	n, err := w.Writer.Write(p)
	if err != nil || n != len(p) {
		return n, badStore
	}
	w.written += int64(n)
	return n, nil
}

// The original pins are the replay inputs. Omitting Replacement preserves
// the exact ZIP comment and package digest for older selections.
type replayPin struct {
	Pin
	Permission  *permission.Selection `json:"permission,omitempty"`
	Replacement *Replacement          `json:"replacement,omitempty"`
}

// Every member is stored verbatim and has a constant header. The ZIP comment
// records the sorted pins for replay. Never extract or follow member paths.
func render(ctx context.Context, root string, q Request, w io.Writer) (Result, error) {
	m, out, err := prepare(ctx, root, q)
	if err != nil {
		return Result{}, err
	}
	h := sha256.New()
	dest := limitedWriter{Writer: io.MultiWriter(w, h)}
	z := zip.NewWriter(&dest)
	add := func(name string, b []byte) error {
		f, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		return err
	}
	seen := map[string]bool{}
	pins := make([]replayPin, 0, len(m.Items))
	blocked := m.excludedChecksums()
	for i := range m.Items {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		e := &m.Items[i]
		input := replayPin{Pin: e.Pin}
		if d := e.Replacement; d != nil {
			input.ID = d.OriginalID
			input.Replacement = &Replacement{Key: e.Key, ImageID: d.ImageID, Rationale: d.Rationale}
		}
		if d := e.Direct; d != nil {
			input.Permission = &d.Selection
			if d.OriginalID != "" {
				input.Pin = Pin{e.Key, "archive_image", d.OriginalID}
			}
		}
		pins = append(pins, input)
		if e.Status != "included" {
			continue
		}
		if !seen[e.SHA] {
			var data []byte
			if e.Direct != nil {
				data, err = permission.VerifiedBytes(root, *e.Direct)
			} else if e.Image != nil {
				data, err = archiveimage.VerifiedBytes(root, *e.Image.Image)
			} else {
				data, err = orthophoto.VerifiedBytes(root, *e.Ortho)
			}
			if err != nil {
				return Result{}, err
			}
			if e.Direct == nil && blockedFile(blocked, data) {
				return Result{}, sameWork
			}
			if err = add(e.Asset, data); err != nil {
				return Result{}, err
			}
			seen[e.SHA] = true
		}
		if e.Image != nil {
			e.Image.Image.Path = e.Asset
		} else if e.Ortho != nil {
			e.Ortho.Path = e.Asset
		}
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil || len(raw) > maxManifest {
		return Result{}, tooLarge
	}
	if err = add("manifest.json", raw); err != nil {
		return Result{}, err
	}
	if err = add("CREDITS.txt", m.credits()); err != nil {
		return Result{}, err
	}
	comment, err := json.Marshal(pins)
	if err != nil || len(marker)+len(comment) > maxComment || z.SetComment(marker+string(comment)) != nil {
		return Result{}, invalid
	}
	if err = z.Close(); err != nil {
		return Result{}, err
	}
	out.ID = hex.EncodeToString(h.Sum(nil))
	out.Bytes = dest.written
	out.Path = folder + "/" + out.ID + ".zip"
	return out, ctx.Err()
}

// Read only the bounded comment from a digest-verified regular file. It is
// untrusted input. Re-rendering checks the entire ZIP, including the directory
// and any extra members, without parsing attacker-supplied ZIP structures.
func pinned(dir *os.Root, id string) (Request, error) {
	if !snapshot.DigestPattern.MatchString(id) {
		return Request{}, fail("invalid_request", "expected package SHA-256")
	}
	name := id + ".zip"
	st, err := dir.Lstat(name)
	if os.IsNotExist(err) {
		return Request{}, fail("package_not_found", "source package is missing")
	}
	if err != nil || !st.Mode().IsRegular() {
		return Request{}, badStore
	}
	if st.Size() > maxZIP {
		return Request{}, tooLarge
	}
	f, err := dir.Open(name)
	if err != nil {
		return Request{}, badStore
	}
	defer f.Close()
	if inside, err := f.Stat(); err != nil || !os.SameFile(st, inside) {
		return Request{}, badStore
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxZIP+1))
	if err != nil || n != st.Size() || hex.EncodeToString(h.Sum(nil)) != id {
		return Request{}, changed
	}
	tail := make([]byte, min(n, maxComment))
	if _, err = f.ReadAt(tail, n-int64(len(tail))); err != nil {
		return Request{}, changed
	}
	pos := bytes.LastIndex(tail, []byte(marker))
	var pins []replayPin
	if pos < 0 || json.Unmarshal(tail[pos+len(marker):], &pins) != nil {
		return Request{}, changed
	}
	q := Request{Partial: true}
	for _, p := range pins {
		if p.Permission != nil {
			if p.Key != p.Permission.Key || p.Replacement != nil {
				return Request{}, changed
			}
			q.Permissions = append(q.Permissions, *p.Permission)
			if p.Kind == "permission_image" {
				if p.ID != p.Permission.ID {
					return Request{}, changed
				}
				continue
			}
		}
		if p.Replacement != nil {
			if p.Key != p.Replacement.Key {
				return Request{}, changed
			}
			q.Replacements = append(q.Replacements, *p.Replacement)
		}
		if p.Kind == "missing" {
			q.Missing = append(q.Missing, p.Key)
		} else {
			q.Items = append(q.Items, p.Pin)
		}
	}
	if _, err = q.pins(); err != nil {
		return Request{}, changed
	}
	return q, nil
}

func read(ctx context.Context, root string, q Lookup) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	d, err := directory(root, false)
	if err != nil {
		return Result{}, err
	}
	defer d.Close()
	pins, err := pinned(d, q.ID)
	if err != nil {
		return Result{}, err
	}
	out, err := render(ctx, root, pins, io.Discard)
	if err != nil {
		return Result{}, err
	}
	if out.ID != q.ID {
		return Result{}, changed
	}
	return out, nil
}

func build(ctx context.Context, root string, q Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if _, err := q.pins(); err != nil {
		return Result{}, err
	}
	d, err := directory(root, true)
	if err != nil {
		return Result{}, err
	}
	defer d.Close()
	temp := ".pending-" + rand.Text()
	f, err := d.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return Result{}, badStore
	}
	defer d.Remove(temp)
	out, err := render(ctx, root, q, f)
	if err != nil {
		f.Close()
		return Result{}, err
	}
	permErr := f.Chmod(0400)
	if err = f.Close(); err != nil || permErr != nil {
		return Result{}, badStore
	}
	if err = ctx.Err(); err != nil {
		return Result{}, err
	}
	if err = d.Link(temp, out.ID+".zip"); err != nil && !os.IsExist(err) {
		return Result{}, badStore
	}
	if _, err = pinned(d, out.ID); err != nil {
		return Result{}, err
	}
	return out, nil
}

// Verify reads the same verified package inventory used by read_source_package.
func Verify(ctx context.Context, root, id string) (Result, error) {
	return read(ctx, root, Lookup{ID: id})
}
