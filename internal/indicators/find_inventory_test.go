package indicators

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func inventoryCode(t *testing.T, err error, code string) {
	t.Helper()
	var got *snapshot.Error
	if !errors.As(err, &got) || got.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}

// Use the same offline expansion and content-addressed store as civic-expand.
func inventorySample(t *testing.T, root, day string, offset int, body string) string {
	t.Helper()
	const host = "analisi.transparenciacatalunya.cat"
	const base = "https://" + host
	const cat = base + "/api/catalog/v1?domains=" + host + "&only=datasets&limit=500&offset=0&order=dataset_id"
	const endpoint = base + "/resource/abcd-1234.json?%24limit=2&%24offset="
	q := portals.Request{Portal: "generalitat", DatasetID: "abcd-1234", Columns: []string{"dia"}, Limit: 1, Offset: offset}
	seed := portals.Seed{
		Portal: q.Portal, DatasetID: q.DatasetID, Route: "socrata", Options: []portals.Request{q},
		Metadata:       []byte(`{"assetType":"dataset","id":"abcd-1234","name":"Rows","columns":[{"fieldName":"dia","dataTypeName":"Calendar date"}]}`),
		MetadataSource: portals.Source{URL: cat, AccessDate: "2025-01-01", SHA256: snapshot.Hash([]byte("bulk")), Bytes: 4},
	}
	data := []byte(body)
	src := portals.Source{URL: endpoint + strconv.Itoa(offset) + "&%24order=%3Aid&%24select=dia", AccessDate: day, SHA256: snapshot.Hash(data), Bytes: len(data)}
	page, err := portals.ReplayExpanded(t.Context(), seed, q, src, data)
	if err != nil {
		t.Fatal(err)
	}
	id, err := portals.SaveSample(t.Context(), root, seed, page, data)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestFindInventoryReplay(t *testing.T) {
	root := t.TempDir()
	const day = "2025-01-02"
	const a = `[{"dia":"2024-01-01"},{"dia":"2024-01-02"}]`
	const b = `[{"dia":"2024-01-02"}]`
	last := inventorySample(t, root, day, 1, b)
	first := inventorySample(t, root, day, 0, a)
	other := inventorySample(t, root, "2025-01-03", 1, b)
	windows, err := findInventory(t.Context(), root)
	if err != nil || len(windows) != 2 {
		t.Fatalf("windows = %d, err = %v", len(windows), err)
	}
	for _, w := range windows {
		if w.Ambiguous {
			t.Fatal("unexpected competing captures")
		}
		if w.Pages[0].Sources[1].AccessDate == day {
			if !slices.Equal(w.IDs, []string{first, last}) || w.Pages[0].Request.Offset != 0 || w.Pages[1].Request.Offset != 1 {
				t.Fatal("wrong ordering", w.IDs)
			}
		} else if !slices.Equal(w.IDs, []string{other}) {
			t.Fatal("missing incomplete window", w.IDs)
		}
	}
	again, err := findInventory(t.Context(), root)
	if err != nil || !reflect.DeepEqual(again, windows) {
		t.Fatalf("nondeterministic inventory: %v", err)
	}
	competing := inventorySample(t, root, day, 1, `[{"dia":"2024-01-03"}]`)
	windows, err = findInventory(t.Context(), root)
	if err != nil || len(windows) != 2 {
		t.Fatal(err)
	}
	i := slices.IndexFunc(windows, func(w sampleWindow) bool { return w.Ambiguous })
	if i < 0 || !slices.Equal(windows[i].IDs, []string{first, min(last, competing), max(last, competing)}) {
		t.Fatal("did not preserve competing captures at the same offset")
	}
	path := filepath.Join(root, "portal-samples", first+".json")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = findInventory(t.Context(), root)
	inventoryCode(t, err, "digest_mismatch")
}

func TestFindWindowIdentity(t *testing.T) {
	key := func(change func(*portals.Result)) string {
		p := portals.Result{
			Mode: "socrata", Request: portals.Request{Columns: []string{"a", "b"}, Limit: 2, Filters: map[string]string{"city": "x"}},
			Sources: []portals.Source{{SHA256: "parent", Extract: &portals.Extract{SHA256: "dataset"}}, {AccessDate: "2025-01-01"}},
		}
		change(&p)
		id, err := windowKey(p)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	base := key(func(*portals.Result) {})
	if key(func(p *portals.Result) { p.Request.Offset = 4 }) != base {
		t.Fatal("offset is not a query dimension")
	}
	for i, change := range []func(*portals.Result){
		func(p *portals.Result) { p.Request.Limit++ },
		func(p *portals.Result) { slices.Reverse(p.Request.Columns) },
		func(p *portals.Result) { p.Request.Filters["city"] = "y" },
		func(p *portals.Result) { p.Sources[0].SHA256 = "other" },
		func(p *portals.Result) { p.Sources[0].Extract.SHA256 = "other" },
		func(p *portals.Result) { p.Sources[1].AccessDate = "2025-01-02" },
		func(p *portals.Result) { p.Mode = "ckan_datastore" },
		func(p *portals.Result) { p.Request.ResourceID = "other" },
	} {
		if key(change) == base {
			t.Errorf("grouped distinct requests for change %d", i)
		}
	}
}

func TestFindInventoryLimits(t *testing.T) {
	root := t.TempDir()
	if windows, err := findInventory(t.Context(), root); err != nil || len(windows) != 0 {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := findInventory(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "portal-samples")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, snapshot.Hash(nil)+".json")
	if err := os.Symlink("missing.json", path); err != nil {
		t.Fatal(err)
	}
	_, err := findInventory(t.Context(), root)
	inventoryCode(t, err, "invalid_store")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, findSampleBytes+1); err != nil {
		t.Fatal(err)
	}
	_, err = findInventory(t.Context(), root)
	inventoryCode(t, err, "budget_exceeded")
	for i := range findEntryLimit {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, err = findInventory(t.Context(), root)
	inventoryCode(t, err, "budget_exceeded")
}

func TestFindScope(t *testing.T) {
	root := t.TempDir()
	inventoryCode(t, findScope(root, &SelectionQuery{}), "invalid_request")
	install := func(folder string, n int) string {
		id := snapshot.Hash([]byte(fmt.Sprint(n)))
		path := filepath.Join(root, folder, id)
		if folder == "portal-catalogs" {
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path+".json", nil, 0600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		return id
	}
	catalog := install("portal-catalogs", 1)
	var q SelectionQuery
	if err := findScope(root, &q); err != nil || q.CatalogID != catalog || len(q.Directories) != 0 {
		t.Fatal(q, err)
	}
	for n := range 24 {
		install("source-directories", n)
	}
	if err := findScope(root, &q); err != nil || len(q.Directories) != 24 || !slices.IsSorted(q.Directories) {
		t.Fatal(q, err)
	}
	install("source-directories", 24)
	inventoryCode(t, findScope(root, &SelectionQuery{}), "invalid_request")
	install("portal-catalogs", 2)
	inventoryCode(t, findScope(root, &SelectionQuery{Directories: q.Directories}), "invalid_request")
	if err := findScope(root, &q); err != nil {
		t.Fatal(err)
	}
}
