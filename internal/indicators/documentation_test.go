package indicators

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
)

func TestDescribeDocumentBounds(t *testing.T) {
	r := sourcedir.Row{}
	describe := func() *SourceDocumentation { return describeDocument("a", sourcedir.Receipt{}, r) }
	if d := describe(); d.Status != "no_text" || d.Parts != 0 {
		t.Fatal(d)
	}
	r.Documentation = []sourcedir.TextEvidence{{Field: "notes", Text: "Updated weekly."}}
	if d := describe(); d.Status != "no_hints" || d.Parts != 1 {
		t.Fatal(d)
	}
	r.Documentation[0].Text = "Dades mensuals."
	for i := range 96 {
		r.Documentation = append(r.Documentation, sourcedir.TextEvidence{
			Field: fmt.Sprintf("fields[%d].description", i), Column: fmt.Sprintf("c%d", i), Text: "Suma",
		})
	}
	if d := describe(); d.Limited || len(d.Columns) != 96 || !d.hasAxis("operation") {
		t.Fatal("lost evidence at the inclusive column hint limit")
	}
	r.Documentation = append(r.Documentation, sourcedir.TextEvidence{
		Field: "fields[96].description", Column: "c96", Text: "Suma",
	})
	d := describe()
	if !d.Limited || d.Status != "hints" || !d.hasAxis("grain") || d.hasAxis("operation") || len(d.Columns) != 0 {
		t.Fatal("oversized column evidence must be omitted as a group, preserving dataset evidence")
	}
}

func TestDocumentationAxes(t *testing.T) {
	op := func(s string) DocHint { return DocHint{Axis: "operation", Value: s} }
	for _, tc := range []struct{ a, b, status, axis string }{
		{"mean", "weighted_arithmetic_mean", "insufficient", "different_specificity"},
		{"count", "distinct_count", "insufficient", "different_specificity"},
		{"sum", "median", "conflicting_hints", "different"},
		{"mean", "mean", "shared_hints", "same"},
	} {
		for _, order := range [][2]string{{tc.a, tc.b}, {tc.b, tc.a}} {
			a, b := order[0], order[1]
			got := compareAxes([]DocHint{op(a)}, []DocHint{op(b)}, false)
			want := AxisMatch{Axis: "operation", Left: a, Right: b, Status: tc.axis}
			if got.Status != tc.status || !slices.Equal(got.Axes, []AxisMatch{want}) {
				t.Errorf("%s versus %s returned %+v, want %s and %+v", a, b, got, tc.status, want)
			}
		}
	}
	day := DocHint{Axis: "grain", Value: "day"}
	mixed := []DocHint{day, op("mean"), op("sum")}
	want := []AxisMatch{
		{Axis: "operation", Status: "ambiguous"},
		{Axis: "grain", Left: "day", Right: "day", Status: "same"},
	}
	if got := compareAxes(mixed, []DocHint{day}, false); got.Status != "ambiguous" || !slices.Equal(got.Axes, want) {
		t.Fatal(got)
	}
	if got := compareAxes(mixed, []DocHint{{Axis: "grain", Value: "year"}}, true); got.Status != "conflicting_hints" {
		t.Fatal("incomplete or ambiguous evidence concealed another axis conflict", got)
	}
}

func TestDocumentationLinksAndColumns(t *testing.T) {
	link := func(id, path string) sourcedir.DatasetLink {
		return sourcedir.DatasetLink{Field: path, Host: "example.org", ID: id}
	}
	marker := func(id string, refs ...sourcedir.DatasetLink) docMarker {
		return indexDoc(SemanticSource{Reference: Reference{Portal: "example.org", Dataset: id}, Documentation: &SourceDocumentation{Directory: id, Upstream: refs}})
	}
	a := marker("a", link("x", "url"), link("y", "resources[0].url"))
	b := marker("b", link("y", "url"), link("x", "resources[1].url"))
	if p := matchDocs(a, b); p.Link != "shared_reference" || p.LeftField != "url" || p.RightField != "resources[1].url" || a.references(b) || p.Status != "unknown" {
		t.Fatal("shared upstream is not a direct link", p)
	}
	if p := matchDocs(a, marker("x", link("a", "url"))); p.Link != "mutual_reference" {
		t.Fatal(p)
	}
	for _, u := range []string{"http://example.org/x", "https://user@example.org/x", "https://other.example.org/x"} {
		x := indexDoc(SemanticSource{Reference: Reference{Portal: "example.org", URL: u, Dataset: "x"}, indexed: &portalcatalog.Entry{}})
		if a.references(x) {
			t.Fatal("untrusted catalog URL matched on the portal label", u)
		}
	}
	if matchDocs(docMarker{}, docMarker{}) != nil {
		t.Fatal("invented documentation")
	}
	a.d.Hints = []DocHint{{Axis: "grain", Value: "year"}}
	a.d.Columns = map[string][]DocHint{"M": {{Axis: "operation", Value: "sum"}}}
	b.d.Columns = map[string][]DocHint{"m": {{Axis: "operation", Value: "sum"}}}
	if p := columnDocs(a, b, "M", "m"); p == nil || p.Status != "shared_hints" || len(p.Axes) != 1 || p.Axes[0].Axis != "operation" {
		t.Fatal(p)
	}
	if columnDocs(a, b, "m", "M") != nil || matchDocs(a, b).Status != "insufficient" {
		t.Fatal("column hints leaked across case or scope")
	}
	if p := columnDocs(a, docMarker{}, "M", "m"); p == nil || p.Status != "insufficient" || len(p.Axes) != 1 || p.Axes[0].Status != "one_sided" {
		t.Fatal(p)
	}
	b.d.Limited = true
	if columnDocs(a, b, "M", "m").Status != "incomplete" || matchDocs(a, b).Status != "incomplete" {
		t.Fatal("ignored extraction limit")
	}
}

func TestDocumentationPinnedCatalog(t *testing.T) {
	root, tools := t.TempDir(), registered(t)
	const day = "2024-06-11"
	const host = "https://analisi.transparenciacatalunya.cat"
	const wrapper = `{"success":true,"result":{"count":1,"results":[{"id":"local","notes":"<p>Dades mensuals.</p> Private prose.","url":"` + host + `/d/abcd-1234"}]}}`
	const original = `{"resultSetSize":1,"results":[{"resource":{"id":"abcd-1234","description":"Datos mensuales.","columns_field_name":["power"],"columns_description":["Media ponderada"]}}]}`
	local := addDirectory(t, root, wrapper, day)
	path := filepath.Join(t.TempDir(), "source.json")
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	pin := snapshot.Hash([]byte(original))
	upstream, err := sourcedir.Install(t.Context(), root, path, host+"/api/catalog/v1", day, pin, false)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := portalcatalog.Install(root, portalcatalog.Assemble([]portalcatalog.Entry{
		{Portal: "city", DatasetID: "local", Title: "Energy", URL: "https://data.example.org/local", AccessDate: day, Status: "metadata_only"},
		{Portal: "region", DatasetID: "abcd-1234", Title: "Consum elèctric", URL: host + "/resource/abcd-1234.csv", AccessDate: day, Status: "metadata_only"},
		{Portal: "other", DatasetID: "abcd-1234", Title: "Other", URL: "https://other.example.org/page", AccessDate: day, Status: "metadata_only"},
		{Portal: "old", DatasetID: "local", Title: "Older", URL: "https://data.example.org/local", AccessDate: "2024-06-10", Status: "metadata_only"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{CatalogID: rec.CatalogID, Directories: []string{local, upstream.ID}}
	call := func(op string, q any) any {
		t.Helper()
		raw, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		return tools.call(t, root, op, string(raw))
	}
	// A direct directory read must supply citations without exposing prose.
	directory := call("semantic_catalog", SemanticQuery{Scope: Scope{Directories: []string{local}}}).(SemanticPage)
	data, err := json.Marshal(directory)
	if err != nil || directory.Total != 1 || strings.Contains(string(data), "Private prose") {
		t.Fatal("unexpected directory output", err)
	}
	page := call("semantic_catalog", SemanticQuery{Scope: scope, DocStatus: "hints", DocAxis: "operation"}).(SemanticPage)
	inv := page.Inventory.Documentation
	if inv == nil || inv.ByStatus["unlinked"] != 2 || inv.ByStatus["hints"] != 2 ||
		inv.DatasetHints["grain"] != 2 || inv.ColumnHints["operation"] != 1 || inv.WithUpstream != 1 {
		t.Fatal(inv)
	}
	if page.Total != 1 || len(page.Rows) != 1 || page.Rows[0].Dataset != "abcd-1234" {
		t.Fatal(page)
	}
	d := page.Rows[0].Documentation
	if d == nil || d.Directory != upstream.ID || d.SHA != pin || d.URL != upstream.Source.URL || d.Date != day || d.Record == "" {
		t.Fatal(d)
	}
	if len(d.Columns["power"]) != 1 || d.Columns["power"][0].Field != "resource.columns_description[0]" {
		t.Fatal(d)
	}
	// Ask for the referenced record on the left, reversing the portal sort.
	q := AuditQuery{Scope: scope, LinkedOnly: true, DocStatus: "shared_hints", Left: page.Rows[0].ID}
	audit := func() Audit { return call("audit_equivalence", q).(Audit) }
	result := audit()
	if result.Total != 1 || len(result.Rows) != 1 || result.Summary.SourceLinks != 1 ||
		result.Summary.Documentation["shared_hints"] != 1 || result.Digest == "" || audit().Digest != result.Digest {
		t.Fatal(result)
	}
	pair := result.Rows[0]
	p := pair.Documentation
	if pair.Verdict != "reference_candidate" || !slices.Contains(pair.Reasons, "no_shared_reviewed_indicator") {
		t.Fatal(pair)
	}
	if p == nil || p.Link != "right_references_left" || p.RightField != "url" || p.RightDirectory != local || p.LeftDirectory != upstream.ID {
		t.Fatal(p)
	}
	q.DocStatus = "conflicting_hints"
	if a := audit(); a.Total != 0 || a.Summary.SourceLinks != 1 {
		t.Fatal(a)
	}

	conflict := addDirectory(t, root, strings.Replace(wrapper, "mensuals", "anuals", 1), day)
	q.Directories = append(q.Directories, conflict)
	q.DocStatus = ""
	if a := audit(); a.Total != 0 || a.Inventory.Documentation.ByStatus["conflict"] != 1 {
		t.Fatal("conflicting record retained a reference", a)
	}
}
