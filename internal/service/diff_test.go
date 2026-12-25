package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func diffFixture(t *testing.T, root, rows string) string {
	t.Helper()
	const name = "transit_relacio_trams.csv"
	body := []byte("Tram,Descripció,Coordenades\n" + rows)
	a, _ := tabular.Adapter(name)
	return diffImport(t, root, name, body, a)
}

func diffImport(t *testing.T, root, name string, body []byte, a snapshot.Adapter) string {
	t.Helper()
	pin := snapshot.Pin{File: name, Synthetic: true, SHA256: snapshot.Hash(body)}
	data, err := json.Marshal(map[string]any{"access_date": "2026-12-18", "inputs": []snapshot.Pin{pin}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path, manifest := filepath.Join(dir, name), filepath.Join(dir, "inputs.json")
	if err = os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(manifest, data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := snapshot.Import(root, manifest, path, "", a)
	if err != nil {
		t.Fatal(err)
	}
	return s.ID
}

func TestDiffKeysAndReplay(t *testing.T) {
	root := t.TempDir()
	q := DiffRequest{BeforeID: diffFixture(t, root, "001,alpha,1\n002,beta,2\n003,gamma,3\n"), AfterID: diffFixture(t, root, "002,beta,2\n001,ALPHA,1\n004,delta,4\n"), KeyColumns: []string{"Tram"}}
	d, err := DiffVersions(root, q)
	if err != nil {
		t.Fatal(err)
	}
	r := d.Rows
	if d.Mode != "keyed" || d.Relationship != "same_distribution_revision" || d.SameSourceBytes || d.SchemaChanged || d.TotalRowsDelta != 0 || r == nil || r.Removed != 1 || r.Added != 1 || r.Unchanged != 1 || r.Modified == nil || *r.Modified != 1 || len(r.Examples) != 3 {
		t.Fatalf("%+v %+v", d, r)
	}
	if !slices.ContainsFunc(r.Examples, func(x DiffExample) bool {
		return reflect.DeepEqual(x, DiffExample{Change: "modified", BeforeRow: 1, AfterRow: 2, Key: []string{"001"}, ChangedColumns: []string{"Descripció"}})
	}) {
		t.Fatal(r.Examples)
	}
	receipt, err := GetEvidence(root, Lookup{d.EvidenceID})
	if err != nil || !reflect.DeepEqual(receipt.Diff, &d) || len(receipt.Additional) != 1 || receipt.Additional[0].ID != q.AfterID {
		t.Fatal(receipt, err)
	}
	_, err = GetEvidence(root, Lookup{d.EvidenceID[:len(d.EvidenceID)-64] + strings.Repeat("0", 64)})
	code(t, err, "evidence_unavailable")
	for _, bad := range [][]string{{"Tram", "Tram"}, {"missing"}, {""}} {
		q.KeyColumns = bad
		_, err = DiffVersions(root, q)
		code(t, err, "invalid_request")
	}
	q.KeyColumns = []string{"Tram", "Descripció"}
	composite, err := DiffVersions(root, q)
	if err != nil || composite.Rows.Removed != 2 || composite.Rows.Added != 2 || *composite.Rows.Modified != 0 {
		t.Fatal(composite.Rows, err)
	}
	q.KeyColumns = nil
	plain, err := DiffVersions(root, q)
	if err != nil || plain.Rows.Modified != nil || plain.Rows.Unchanged != 1 || plain.Rows.Added != 2 || plain.Rows.Removed != 2 {
		t.Fatal(plain.Rows, err)
	}
	src := filepath.Join(root, q.AfterID, "source.csv")
	if err = os.Chmod(src, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(src, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = GetEvidence(root, Lookup{d.EvidenceID})
	code(t, err, "digest_mismatch")
}

func TestDiffDuplicatesAndIdentity(t *testing.T) {
	root := t.TempDir()
	q := DiffRequest{BeforeID: diffFixture(t, root, "1,A,x\n1,A,x\n1,A,x\n2,B,y\n"), AfterID: diffFixture(t, root, "2,B,y\n1,A,x\n2,B,y\n")}
	d, err := DiffVersions(root, q)
	if err != nil || d.Mode != "multiset" || d.Rows.Unchanged != 2 || d.Rows.Added != 1 || d.Rows.Removed != 2 || d.TotalRowsDelta != -1 {
		t.Fatal(d.Rows, err)
	}
	q.KeyColumns = []string{"Tram"}
	_, err = DiffVersions(root, q)
	code(t, err, "ambiguous_key")
	q.BeforeID = diffFixture(t, root, "1,A,x\n2,B,y\n")
	q.KeyColumns = []string{"Descripció"}
	for _, rows := range []string{"1,A,x\n2,A,y\n", "1, ,x\n", "1,,x\n"} {
		q.AfterID = diffFixture(t, root, rows)
		_, err = DiffVersions(root, q)
		code(t, err, "ambiguous_key")
	}
	q.KeyColumns = []string{"Tram"}
	q.AfterID = diffFixture(t, root, " 1,A,x\n2,B,y\n")
	d, err = DiffVersions(root, q)
	if err != nil || d.Rows.Unchanged != 1 || d.Rows.Added != 1 || d.Rows.Removed != 1 {
		t.Fatal(d.Rows, err)
	}
	q.TrimKeySpace = true
	d, err = DiffVersions(root, q)
	if err != nil || d.Rows.Unchanged != 2 {
		t.Fatal(d.Rows, err)
	}
	q.AfterID = diffFixture(t, root, " 1,A,x\n1,B,y\n")
	_, err = DiffVersions(root, q)
	code(t, err, "ambiguous_key")
	q.AfterID = prepareRoad(t, root)
	_, err = DiffVersions(root, q)
	code(t, err, "invalid_request")
}

func TestDiffManifestAndBounds(t *testing.T) {
	root := t.TempDir()
	id := prepare(t, root, fixture.Rows).SnapshotID
	q := DiffRequest{BeforeID: id, AfterID: id}
	d, err := DiffVersions(root, q)
	if err != nil || d.Mode != "manifest" || d.Relationship != "same_snapshot" || !d.SameSourceBytes || d.Rows != nil || d.Before.TotalRows != 5 {
		t.Fatal(d, err)
	}
	q.KeyColumns = []string{"Id_Instal"}
	_, err = DiffVersions(root, q)
	code(t, err, "unsupported_edition")
	q = DiffRequest{BeforeID: diffFixture(t, root, "1,A,x\n"), AfterID: diffFixture(t, root, "2,A,x\n3,C,y\n4,G,z\n5,P,w\n6,N,v\n"+strings.Repeat("A", 500)+",Z,e\n"), KeyColumns: []string{"Tram"}}
	d, err = DiffVersions(root, q)
	if err != nil || d.Rows.Added != 6 || len(d.Rows.Examples) != 4 {
		t.Fatal(d.Rows, err)
	}
	for _, x := range d.Rows.Examples {
		if len(strings.Join(x.Key, "")) > 256 {
			t.Fatal("unbounded key")
		}
	}
	q.KeyColumns = []string{strings.Repeat("s", 1500)}
	_, err = DiffVersions(root, q)
	code(t, err, "invalid_request")
}

func TestDiffPackSchema(t *testing.T) {
	root := t.TempDir()
	add := func(data string) string {
		header, _, _ := strings.Cut(data, "\n")
		p := &snapshot.Profile{City: "sample", Title: "Roads", Columns: strings.Split(header, ","), KeyColumns: []string{"id"}}
		return diffImport(t, root, "sample.csv", []byte(data), tabular.PackAdapter("pack:sample:roads", "Synthetic", p))
	}
	a := add("id,name,old\n01,A,x\n02,B,y\n")
	b := add("new,name,id\nz,B,02\nw,C,01\n")
	q := DiffRequest{BeforeID: a, AfterID: b}
	d, err := DiffVersions(root, q)
	if err != nil || !d.SchemaChanged || d.Mode != "keyed" || !slices.Equal(d.Request.KeyColumns, []string{"id"}) || !slices.Equal(d.AddedColumns, []string{"new"}) || !slices.Equal(d.RemovedColumns, []string{"old"}) || d.Rows.Unchanged != 1 || *d.Rows.Modified != 1 {
		t.Fatal(d, err)
	}
	q.KeyColumns = []string{}
	d, err = DiffVersions(root, q)
	if err != nil || d.Mode != "manifest" || d.Rows != nil {
		t.Fatal(d, err)
	}
	if _, err = GetEvidence(root, Lookup{d.EvidenceID}); err != nil {
		t.Fatal(err)
	}
	q.AfterID = add("old,name,id\ny,B,02\nx,A,01\n")
	d, err = DiffVersions(root, q)
	if err != nil || !d.SchemaChanged || d.Mode != "multiset" || d.Rows.Unchanged != 2 {
		t.Fatal(d, err)
	}
	if _, err = GetEvidence(root, Lookup{d.EvidenceID}); err != nil {
		t.Fatal(err)
	}
}
