package portals

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func stagedPage(t *testing.T, store, staging, capture string, offset int) string {
	t.Helper()
	ctx := t.Context()
	e := new(Engine)
	page := ExpansionPage{Columns: []string{"dia"}, Limit: 1, Offset: offset}
	preview, err := e.ExpandOne(ctx, store, capture, page, false)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`[{"dia":"2025-04-04"}]`)
	e.cache = map[string]cacheItem{preview.URL: {p: payload{expandedReceipt(preview.URL, body), body}, at: time.Now()}}
	r, err := e.StageOne(ctx, store, staging, capture, page)
	if err != nil || r.URL != preview.URL || r.DryRun || r.Rows != 1 || r.SampleID == "" || r.Receipt == nil {
		t.Fatal(r, err)
	}
	got, err := ReadSample(ctx, staging, r.SampleID)
	if err != nil || len(got.Rows) != 1 || !reflect.DeepEqual(got.Request, preview.Request) ||
		!reflect.DeepEqual(got.Sources, []Source{preview.MetadataSource, *r.Receipt}) {
		t.Fatal(got, err)
	}
	return r.SampleID
}

func TestStageOneOfflineReplay(t *testing.T) {
	store, staging := t.TempDir(), t.TempDir()
	ctx := t.Context()
	a := onePageSeed(t, store, false)
	id := stagedPage(t, store, staging, a.CaptureID, 0)
	if _, err := os.Lstat(filepath.Join(store, sampleDir)); !os.IsNotExist(err) {
		t.Fatal("staging touched the store", err)
	}
	for i := 0; i < 2; i++ {
		if err := PublishSamples(ctx, store, staging, []string{id, id}, nil); err != nil {
			t.Fatal(err)
		}
	}
	src, err := os.Lstat(filepath.Join(staging, sampleDir, id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	dst, err := os.Lstat(filepath.Join(store, sampleDir, id+".json"))
	if err != nil || !os.SameFile(src, dst) || dst.Mode().Perm() != 0400 {
		t.Fatal("expected a read-only hard link", err)
	}
	if err := os.Remove(filepath.Join(staging, sampleDir, id+".json")); err != nil {
		t.Fatal(err)
	}
	got, err := ReadSample(ctx, store, id)
	if err != nil || got.Rows[0]["dia"] != "2025-04-04" {
		t.Fatal(got, err)
	}
}

func TestPublishSamplesPreflight(t *testing.T) {
	store, staging := t.TempDir(), t.TempDir()
	a := onePageSeed(t, store, false)
	first := stagedPage(t, store, staging, a.CaptureID, 0)
	last := stagedPage(t, store, staging, a.CaptureID, 1)
	requireSampleCode(t, PublishSamples(t.Context(), store, staging, []string{first, "../outside"}, nil), "invalid_request")
	path := filepath.Join(staging, sampleDir, last+".json")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	requireSampleCode(t, PublishSamples(t.Context(), store, staging, []string{first, last}, nil), "store_error")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(staging, sampleDir, first+".json"), path); err != nil {
		t.Fatal(err)
	}
	requireSampleCode(t, PublishSamples(t.Context(), store, staging, []string{first, last}, nil), "sample_not_found")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0400); err != nil {
		t.Fatal(err)
	}
	requireSampleCode(t, PublishSamples(t.Context(), store, staging, []string{first, last}, nil), "digest_mismatch")
	if _, err := os.Lstat(filepath.Join(store, sampleDir)); !os.IsNotExist(err) {
		t.Fatal("published partial batch", err)
	}
}

func TestStageOneGuards(t *testing.T) {
	store, staging := t.TempDir(), t.TempDir()
	e := new(Engine)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.StageOne(canceled, store, staging, "", ExpansionPage{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	_, err := e.StageOne(t.Context(), store, store, "", ExpansionPage{})
	requireSampleCode(t, err, "store_error")
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(staging, link); err != nil {
		t.Fatal(err)
	}
	_, err = e.StageOne(t.Context(), store, link, "", ExpansionPage{})
	requireSampleCode(t, err, "store_error")
	if err := os.Symlink(t.TempDir(), filepath.Join(store, sampleDir)); err != nil {
		t.Fatal(err)
	}
	requireSampleCode(t, PublishSamples(t.Context(), store, staging, []string{"unused"}, nil), "store_error")
}

type cancelOnPublish struct {
	context.Context
	cancel context.CancelFunc
	path   string
}

func (c cancelOnPublish) Err() error {
	if _, err := os.Lstat(c.path); err == nil {
		c.cancel()
	}
	return c.Context.Err()
}

func TestPublishSamplesRollback(t *testing.T) {
	store, staging := t.TempDir(), t.TempDir()
	a := onePageSeed(t, store, false)
	existing := stagedPage(t, store, staging, a.CaptureID, 0)
	fresh := stagedPage(t, store, staging, a.CaptureID, 1)
	if err := PublishSamples(t.Context(), store, staging, []string{existing}, nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store, sampleDir, fresh+".json")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := PublishSamples(cancelOnPublish{ctx, cancel, path}, store, staging, []string{existing, fresh}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("canceled page retained", err)
	}
	if _, err := ReadSample(t.Context(), store, existing); err != nil {
		t.Fatal("existing page lost", err)
	}
	if err := os.WriteFile(path, []byte("existing"), 0400); err != nil {
		t.Fatal(err)
	}
	requireSampleCode(t, PublishSamples(t.Context(), store, staging, []string{fresh}, nil), "digest_mismatch")
	if data, err := os.ReadFile(path); err != nil || string(data) != "existing" {
		t.Fatal("existing file overwritten", err)
	}
}

func TestPublishSamplesVerify(t *testing.T) {
	store, staging := t.TempDir(), t.TempDir()
	a := onePageSeed(t, store, false)
	existing := stagedPage(t, store, staging, a.CaptureID, 0)
	fresh := stagedPage(t, store, staging, a.CaptureID, 1)
	if err := PublishSamples(t.Context(), store, staging, []string{existing}, nil); err != nil {
		t.Fatal(err)
	}
	ids := []string{existing, fresh}
	failure := errors.New("inventory changed")
	for _, want := range []error{failure, nil} {
		calls := 0
		err := PublishSamples(t.Context(), store, staging, ids, func() error {
			calls++
			for _, id := range ids {
				if _, err := ReadSample(t.Context(), store, id); err != nil {
					t.Fatal("incomplete installed batch during verification", err)
				}
			}
			return want
		})
		if !errors.Is(err, want) || calls != 1 {
			t.Fatal(err, calls)
		}
		if _, err := ReadSample(t.Context(), store, existing); err != nil {
			t.Fatal("existing page lost", err)
		}
		_, err = ReadSample(t.Context(), store, fresh)
		if want != nil {
			requireSampleCode(t, err, "sample_not_found")
		} else if err != nil {
			t.Fatal("verified page lost", err)
		}
	}
}

func TestCheckSampleOrder(t *testing.T) {
	store := t.TempDir()
	a := onePageSeed(t, store, true)
	ctx := t.Context()
	save := func(offset int, first, last string) string {
		t.Helper()
		page := ExpansionPage{Columns: []string{"lat"}, Limit: 2, Offset: offset}
		body := ckanSuccess(fmt.Sprintf(`{"resource_id":%q,"limit":2,"offset":%d,"total":4,
			"fields":[{"id":"_id","type":"int"},{"id":"lat"},{"id":"lon"},{"id":"day"}],
			"records":[{"_id":%s,"lat":"41.5","lon":"2.2","day":"2025-01-01"},
			           {"_id":%s,"lat":"41.7","lon":"2.3","day":"2025-01-02"}]}`, ckanRID, offset, first, last))
		r, err := expandOne(ctx, store, a.CaptureID, page, func(_ context.Context, u string) (payload, error) {
			return payload{expandedReceipt(u, body), body}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		got, err := ReadSample(ctx, store, r.SampleID)
		if err != nil || len(got.Rows) != 2 || len(got.Rows[0]) != 1 || got.Rows[0]["lat"] != "41.5" {
			t.Fatal("ordinary replay changed", got, err)
		}
		return r.SampleID
	}
	first := save(0, "1", "5")
	if err := CheckSampleOrder(ctx, store, []string{first, save(2, "9007199254740992", "9007199254740993")}); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"5", "6"}, {"4", "7"}, {"7", "7"}, {"8", "7"}, {"6.1", "7"}, {`"6"`, "7"}, {"null", "7"}} {
		requireSampleCode(t, CheckSampleOrder(ctx, store, []string{first, save(2, pair[0], pair[1])}), "schema_changed")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := CheckSampleOrder(canceled, store, []string{first}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
