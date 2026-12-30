package sourcedir

import (
	"strings"
	"testing"
)

const datosSource = "https://datos.gob.es/virtuoso/sparql?query=SELECT+%3Fdataset+%3Fpublisher+%3Ftitle&format=application%2Fsparql-results%2Bjson"
const datosEntry = `{"dataset":{"type":"uri","value":"https://datos.gob.es/catalogo/l01080193-cycle"},"publisher":{"type":"uri","value":"http://datos.gob.es/recurso/sector-publico/org/Organismo/L01080193"},"title":{"type":"literal","xml:lang":"es","value":"Carriles bici"},"identifier":{"type":"literal","value":"https://example.org/download?token=test"}}`
const datosHead = `{"head":{"vars":["dataset","publisher","title","identifier","areas"]},"results":{"bindings":[`

func TestDatosDirectoryIsMetadataOnly(t *testing.T) {
	root := t.TempDir()
	raw := datosHead + datosEntry + `]}}`
	id := importFile(t, root, raw, datosSource)
	report, err := discover(t.Context(), root, Request{DirectoryID: id, Query: "bici"})
	if err != nil || len(report.Rows) != 1 || report.Total != 1 {
		t.Fatal(report, err)
	}
	r := report.Rows[0]
	if r.Route != "catalogue_record" || r.Status != "metadata_only" || r.Title != "Carriles bici" ||
		r.API != "datos_gob_es_sparql" || r.ID != "l01080193-cycle" || r.Endpoint != datosDatasetPrefix+r.ID ||
		r.Resources != 0 || r.Publisher != "" || r.PublisherField != "" {
		t.Fatalf("unexpected inferred access: %+v", r)
	}
	// A title update is not a new download or a change to the record URL.
	other := importFile(t, root, strings.Replace(raw, "bici", "bici ciudad", 1), datosSource)
	change, err := discover(t.Context(), root, Request{DirectoryID: other, CompareTo: id})
	if err != nil || change.Changes["changed"] != 1 || *change.AccessChanges != 0 {
		t.Fatal(change, err)
	}
}

func TestDatosRejectsOtherProjections(t *testing.T) {
	raw := datosHead + datosEntry + `]}}`
	for _, tc := range []struct{ url, doc string }{
		{source, raw},
		{strings.Replace(datosSource, "datos.gob.es", "datos.gob.es.example", 1), raw},
		{datosSource, datosHead + `]}}`},
		{datosSource, datosHead + datosEntry + "," + datosEntry + `]}}`},
		{datosSource, strings.Replace(raw, "/catalogo/", "/catalogo/a/resource/", 1)},
		{datosSource, strings.Replace(raw, "l01080193-cycle", "bad?token=test", 1)},
		{datosSource, strings.Replace(raw, "/Organismo/", "/another/", 1)},
		{datosSource, strings.Replace(raw, "L01080193", "L02000008", 1)},
		{datosSource, strings.Replace(raw, "Carriles bici", " ", 1)},
		{datosSource, strings.Replace(raw, "-cycle", "-cycle%2Fasset", 1)},
		{datosSource, strings.Replace(raw, `"areas"`, `"distribution"`, 1)},
		{datosSource, strings.Replace(raw, `"uri"`, `"literal"`, 1)},
		{datosSource, strings.Replace(raw, "https://datos.gob.es/", "https://unrelated.example/", 1)},
		{datosSource, `<html><title>Sitio en mantenimiento</title></html>`},
	} {
		if _, err := parse(tc.url, []byte(tc.doc)); err == nil {
			t.Fatal("accepted a non-directory", tc.url)
		}
	}
}
