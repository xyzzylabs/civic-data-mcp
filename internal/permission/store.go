package permission

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	permissionDir = "archive-permissions"
	ledgerFile    = "ledger.json"
	writerLock    = ".writer"
	maxLedger     = 4 << 20
	maxRecords    = 512
	maxDocuments  = 128 << 20
)

var (
	damaged     = fail("digest_mismatch", "permission ledger or evidence differs from its pin")
	unsafeStore = fail("store_error", "cannot access the private permission store")
	fullStore   = fail("budget_exceeded", "permission store exceeds its record, document or size limit")
)

// A single ordered index commits all cases together. Removing a denial or
// revocation invalidates the index. This cannot detect a trusted operator
// restoring an earlier, complete store or forging the evidence itself.
type ledger struct {
	Schema  string          `json:"schema"`
	SHA     string          `json:"sha256"`
	Records json.RawMessage `json:"records"`
}

func encodeLedger(rows []Record) ([]byte, error) {
	b, err := json.Marshal(rows)
	if err != nil {
		return nil, unsafeStore
	}
	raw, err := json.Marshal(ledger{"archive-permissions/v1", snapshot.Hash(b), b})
	if err != nil {
		return nil, unsafeStore
	}
	if len(raw) > maxLedger || len(rows) > maxRecords {
		return nil, fullStore
	}
	return raw, nil
}

func decodeLedger(raw []byte) ([]Record, error) {
	var index ledger
	if json.Unmarshal(raw, &index) != nil || snapshot.Hash(index.Records) != index.SHA {
		return nil, damaged
	}
	dec := json.NewDecoder(bytes.NewReader(index.Records))
	if token, err := dec.Token(); err != nil || token != json.Delim('[') {
		return nil, damaged
	}
	rows := []Record{}
	for dec.More() {
		if len(rows) >= maxRecords {
			return nil, fullStore
		}
		var r Record
		if dec.Decode(&r) != nil || r.ID != entryID(r.Entry) {
			return nil, damaged
		}
		rows = append(rows, r)
	}
	// Reject unknown fields, duplicate keys and noncanonical encodings.
	canonical, err := encodeLedger(rows)
	if err != nil || !bytes.Equal(raw, canonical) {
		return nil, damaged
	}
	if _, err = validateHistory(rows, today()); err != nil {
		return nil, damaged
	}
	return rows, nil
}

func openStore(root string, create bool) (*os.Root, error) {
	path := filepath.Join(root, permissionDir)
	if create && os.MkdirAll(path, 0700) != nil {
		return nil, unsafeStore
	}
	st, err := os.Lstat(path)
	if !create && os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !st.IsDir() {
		return nil, unsafeStore
	}
	d, err := os.OpenRoot(path)
	if err != nil {
		return nil, unsafeStore
	}
	if check, err := d.Stat("."); err != nil || !os.SameFile(st, check) {
		d.Close()
		return nil, unsafeStore
	}
	return d, nil
}

// The CLI supplies the only external paths. Never propagate filenames or
// operating system errors into receipts or protocol output.
func localFile(path string, limit int64) ([]byte, error) {
	bad := fail("invalid_request", "expected a local regular evidence file without symlinks")
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, bad
	}
	// macOS provides /tmp and /var as system aliases under /private.
	// Accept those roots but no symlinks added below them.
	if runtime.GOOS == "darwin" && (strings.HasPrefix(absolute, "/tmp/") || strings.HasPrefix(absolute, "/var/")) {
		absolute = "/private" + absolute
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil || resolved != absolute {
		return nil, bad
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, bad
	}
	// Open the checked path even if the original spelling contained "..".
	path = absolute
	return readBounded(before, limit, func() (*os.File, error) { return os.Open(path) })
}

func readBounded(st os.FileInfo, limit int64, open func() (*os.File, error)) ([]byte, error) {
	if !st.Mode().IsRegular() {
		return nil, unsafeStore
	}
	if st.Size() < 1 || st.Size() > limit {
		return nil, fullStore
	}
	f, err := open()
	if err != nil {
		return nil, unsafeStore
	}
	defer f.Close()
	if inside, err := f.Stat(); err != nil || !os.SameFile(st, inside) || inside.Size() != st.Size() {
		return nil, unsafeStore
	}
	b := make([]byte, st.Size())
	if _, err := io.ReadFull(f, b); err != nil {
		return nil, unsafeStore
	}
	var extra [1]byte
	if _, err := f.Read(extra[:]); err != io.EOF {
		return nil, unsafeStore
	}
	return b, nil
}

func blob(d *os.Root, sha, suffix string, limit int64) ([]byte, error) {
	if !snapshot.DigestPattern.MatchString(sha) {
		return nil, damaged
	}
	name := sha + suffix
	st, err := d.Lstat(name)
	if err != nil {
		return nil, damaged
	}
	b, err := readBounded(st, limit, func() (*os.File, error) { return d.Open(name) })
	if err != nil {
		return nil, err
	}
	if snapshot.Hash(b) != sha {
		return nil, damaged
	}
	return b, nil
}

func imageBytes(root, sha string) ([]byte, error) {
	d, err := openStore(root, false)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, damaged
	}
	defer d.Close()
	return blob(d, sha, ".jpg", maxImage)
}

func emptyStore(d *os.Root) bool {
	f, err := d.Open(".")
	if err != nil {
		return false
	}
	defer f.Close()
	names, err := f.Readdirnames(2)
	return (err == nil || err == io.EOF) && (len(names) == 0 || len(names) == 1 && names[0] == writerLock)
}

// Check the entire document chain on every decision. JPEGs are verified
// separately at selection, avoiding repeated decoding of unrelated images.
func loadLedger(ctx context.Context, d *os.Root) ([]Record, int, error) {
	st, err := d.Lstat(ledgerFile)
	if os.IsNotExist(err) && emptyStore(d) {
		return []Record{}, 0, nil
	}
	if err != nil {
		return nil, 0, damaged
	}
	raw, err := readBounded(st, maxLedger, func() (*os.File, error) { return d.Open(ledgerFile) })
	if err != nil {
		return nil, 0, err
	}
	rows, err := decodeLedger(raw)
	if err != nil {
		return nil, 0, err
	}
	seen := map[string]bool{}
	total := 0
	for _, r := range rows {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if seen[r.DocumentSHA] {
			continue
		}
		doc, err := blob(d, r.DocumentSHA, ".doc", maxDoc)
		if err != nil {
			return nil, 0, err
		}
		seen[r.DocumentSHA] = true
		total += len(doc)
		if total > maxDocuments {
			return nil, 0, fullStore
		}
	}
	return rows, total, ctx.Err()
}

func records(ctx context.Context, root string) ([]Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d, err := openStore(root, false)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return []Record{}, nil
	}
	defer d.Close()
	rows, _, err := loadLedger(ctx, d)
	return rows, err
}

// All evidence is installed by digest before the atomic ledger switch.
// Orphaned objects after a failed write cannot grant any permission.
func publish(d *os.Root, name string, b []byte) error {
	tmp := ".pending-" + rand.Text()
	f, err := d.OpenFile(tmp, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return unsafeStore
	}
	defer d.Remove(tmp)
	n, err := f.Write(b)
	if err != nil || n != len(b) || f.Chmod(0400) != nil || f.Sync() != nil {
		f.Close()
		return unsafeStore
	}
	if f.Close() != nil {
		return unsafeStore
	}
	if name == ledgerFile {
		if d.Rename(tmp, name) != nil {
			return unsafeStore
		}
	} else if err = d.Link(tmp, name); err != nil {
		if !os.IsExist(err) {
			return unsafeStore
		}
		// A pre-existing path must hold the same bytes, even after an interrupted write.
		if _, err = blob(d, snapshot.Hash(b), filepath.Ext(name), int64(len(b))); err != nil {
			return err
		}
	}
	return nil
}

// Bounded, cross-process exclusion. Never automatically take over a stale
// lock after a crash. An operator must check that the writer has stopped.
func lockLedger(ctx context.Context, d *os.Root) error {
	for i := 0; i < 100; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := d.Mkdir(writerLock, 0700)
		if err == nil {
			return nil
		}
		if !os.IsExist(err) {
			return unsafeStore
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return fail("permission_conflict", "permission writer busy, check for an interrupted import")
}

func appendRecord(ctx context.Context, root string, r Record, doc, media []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(doc) < 1 || len(doc) > maxDoc || len(media) > maxImage {
		return "", fullStore
	}
	if r.ID != "" {
		return "", invalid
	}
	if snapshot.Hash(doc) != r.DocumentSHA || (r.ImageSHA == "") != (len(media) == 0) || r.ImageSHA != "" && snapshot.Hash(media) != r.ImageSHA {
		return "", damaged
	}
	r.ID = entryID(r.Entry)
	d, err := openStore(root, true)
	if err != nil {
		return "", err
	}
	defer d.Close()
	if err = lockLedger(ctx, d); err != nil {
		return "", err
	}
	defer d.Remove(writerLock)
	rows, total, err := loadLedger(ctx, d)
	if err != nil {
		return "", err
	}
	for i := len(rows) - 1; i >= 0; i-- {
		old := rows[i]
		if old.CaseID != r.CaseID {
			continue
		}
		if old.ID == r.ID {
			if r.ImageSHA != "" {
				if _, err = blob(d, r.ImageSHA, ".jpg", maxImage); err != nil {
					return "", err
				}
			}
			return r.ID, nil
		}
		break
	}
	// Another process may have changed this case or registered the
	// document elsewhere since the initial operator validation.
	updated := append(rows, r)
	if _, err = validateHistory(updated, today()); err != nil {
		return "", err
	}
	if total+len(doc) > maxDocuments && !slices.ContainsFunc(rows, func(v Record) bool { return v.DocumentSHA == r.DocumentSHA }) {
		return "", fullStore
	}
	raw, err := encodeLedger(updated)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		initial, _ := encodeLedger([]Record{})
		if err = publish(d, ledgerFile, initial); err != nil {
			return "", err
		}
	}
	if err = publish(d, r.DocumentSHA+".doc", doc); err != nil {
		return "", err
	}
	if r.ImageSHA != "" {
		if err = publish(d, r.ImageSHA+".jpg", media); err != nil {
			return "", err
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = publish(d, ledgerFile, raw); err != nil {
		return "", err
	}
	return r.ID, nil
}
