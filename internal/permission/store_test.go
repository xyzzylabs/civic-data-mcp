package permission

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func storeRecord(caseID, prev, status, doc string) Record {
	r := Record{Entry: Entry{
		CaseID: caseID, PreviousID: prev, Archive: "City archive", Key: "harbor", Project: "Harbor plans",
		References: []string{"box 12"}, Status: status, Date: "2024-06-01", DocumentSHA: snapshot.Hash([]byte(doc)),
	}}
	if status == "granted" {
		r.Grant = &Grant{Reference: "box 12", Title: "Pier", Credit: "City archive", Conditions: "Credit required", Channels: []string{"exhibition"}, Territories: []string{"ES"}, Commercial: "noncommercial", Edits: []string{"unchanged"}, MaxAppearances: 1, From: "2024-06-01", Until: "perpetual", Reviewed: true, LocalCopy: true}
	}
	return r
}

func storeCode(t *testing.T, err error, want string) {
	t.Helper()
	var status *snapshot.Error
	if !errors.As(err, &status) || status.Code != want {
		t.Fatalf("expected %s, got %v", want, err)
	}
}

func TestStoreHistoryAndEvidence(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	dir := filepath.Join(root, permissionDir)
	if rows, err := records(ctx, root); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("reader created a store")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	doc := []byte("Letter with private contact details")
	r := storeRecord("one", "", "granted", string(doc))
	id, err := appendRecord(ctx, root, r, doc, nil)
	if err != nil || id != entryID(r.Entry) {
		t.Fatal(id, err)
	}
	retry, err := appendRecord(ctx, root, r, doc, nil)
	if err != nil || retry != id {
		t.Fatal("retry", retry, err)
	}
	var img bytes.Buffer
	if err := jpeg.Encode(&img, image.NewGray(image.Rect(0, 0, 3, 2)), nil); err != nil {
		t.Fatal(err)
	}
	r.PreviousID = id
	r.ImageSHA = snapshot.Hash(img.Bytes())
	if _, err = appendRecord(ctx, root, r, doc, []byte("unrelated")); err == nil {
		t.Fatal("wrong media")
	}
	next, err := appendRecord(ctx, root, r, doc, img.Bytes())
	if err != nil || next == id {
		t.Fatal(next, err)
	}
	if b, err := imageBytes(root, r.ImageSHA); err != nil || !bytes.Equal(b, img.Bytes()) {
		t.Fatal(err)
	}
	final, err := appendRecord(ctx, root, storeRecord("one", next, "revoked", "withdrawn"), []byte("withdrawn"), nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := records(ctx, root)
	if err != nil || len(rows) != 3 || rows[0].ID != id || rows[1].ID != next || rows[2].ID != final {
		t.Fatal(rows, err)
	}
	for _, entry := range []Record{r, storeRecord("two", "", "granted", string(doc)), storeRecord("one", final, "granted", string(doc))} {
		var data []byte
		if entry.ImageSHA != "" {
			data = img.Bytes()
		}
		_, err = appendRecord(ctx, root, entry, doc, data)
		storeCode(t, err, "permission_conflict")
	}
	raw, err := os.ReadFile(filepath.Join(dir, ledgerFile))
	if err != nil || bytes.Contains(raw, doc) {
		t.Fatal("private text leaked into ledger", err)
	}
	for _, name := range []string{ledgerFile, r.DocumentSHA + ".doc", r.ImageSHA + ".jpg"} {
		if st, err := os.Lstat(filepath.Join(dir, name)); err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
			t.Fatal(name, st, err)
		}
	}
	// A removed final revision must not silently restore a grant.
	var index ledger
	if err = json.Unmarshal(raw, &index); err != nil {
		t.Fatal(err)
	}
	index.Records, _ = json.Marshal(rows[:2])
	truncated, _ := json.Marshal(index)
	if _, err = decodeLedger(truncated); err == nil {
		t.Fatal("missing revocation accepted")
	}
	if err = os.Remove(filepath.Join(dir, ledgerFile)); err != nil {
		t.Fatal(err)
	}
	_, err = records(ctx, root)
	storeCode(t, err, "digest_mismatch")
	_, err = appendRecord(ctx, root, storeRecord("new", "", "draft", "fresh"), []byte("fresh"), nil)
	storeCode(t, err, "digest_mismatch")
}

func TestStoreCompareAndAppend(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	draft := storeRecord("case", "", "draft", "original")
	id, err := appendRecord(ctx, root, draft, []byte("original"), nil)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	outcomes := make(chan error, 2)
	for _, letter := range []string{"letter A", "letter B"} {
		go func() {
			<-start
			_, err := appendRecord(ctx, root, storeRecord("case", id, "submitted", letter), []byte(letter), nil)
			outcomes <- err
		}()
	}
	close(start)
	a, b := <-outcomes, <-outcomes
	if a == nil {
		a, b = b, a
	}
	if b != nil {
		t.Fatal(a, b)
	}
	storeCode(t, a, "permission_conflict")
	rows, err := records(ctx, root)
	if err != nil || len(rows) != 2 || rows[1].PreviousID != id {
		t.Fatal(rows, err)
	}
	_, err = appendRecord(ctx, root, storeRecord("another", "", "granted", "original"), []byte("original"), nil)
	storeCode(t, err, "permission_conflict")
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = appendRecord(cancelCtx, root, draft, []byte("original"), nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestStoreRegularFilesAndTampering(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	source := filepath.Join(root, "private-letter.txt")
	if err := os.WriteFile(source, []byte("letter"), 0600); err != nil {
		t.Fatal(err)
	}
	if b, err := localFile(source, 6); err != nil || string(b) != "letter" {
		t.Fatal(err)
	}
	if _, err := localFile(source, 5); err == nil || strings.Contains(err.Error(), source) {
		t.Fatal("overflow or disclosure", err)
	}
	if _, err := localFile(root, 1024); err == nil {
		t.Fatal("read directory")
	}
	r := storeRecord("one", "", "draft", "letter")
	if _, err := appendRecord(ctx, root, r, []byte("bad"), nil); err == nil {
		t.Fatal("wrong document")
	}
	if _, err := appendRecord(ctx, root, r, []byte("letter"), nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, permissionDir, r.DocumentSHA+".doc")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("forged"), 0400); err != nil {
		t.Fatal(err)
	}
	_, err := records(ctx, root)
	storeCode(t, err, "digest_mismatch")
	if _, err = imageBytes(root, "../private-letter"); err == nil {
		t.Fatal("unsafe digest")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(source, path); err != nil {
		t.Fatal(err)
	}
	if _, err = records(ctx, root); err == nil {
		t.Fatal("accepted linked document")
	}
	if _, err = localFile(path, 6); err == nil {
		t.Fatal("accepted linked input")
	}
	if err = os.Symlink(source, filepath.Join(root, permissionDir, r.DocumentSHA+".jpg")); err != nil {
		t.Fatal(err)
	}
	if _, err = imageBytes(root, r.DocumentSHA); err == nil {
		t.Fatal("accepted linked JPEG")
	}
	dst := t.TempDir()
	if err = os.Symlink(root, filepath.Join(dst, "alias")); err != nil {
		t.Fatal(err)
	}
	if _, err = localFile(filepath.Join(dst, "alias", "private-letter.txt"), 6); err == nil {
		t.Fatal("accepted linked input parent")
	}
	if err = os.Symlink(filepath.Join(root, permissionDir), filepath.Join(dst, permissionDir)); err != nil {
		t.Fatal(err)
	}
	if _, err = records(ctx, dst); err == nil {
		t.Fatal("accepted linked ledger directory")
	}
}
