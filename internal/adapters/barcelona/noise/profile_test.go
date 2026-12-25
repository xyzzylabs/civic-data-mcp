package noise

import (
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestSourceReferences(t *testing.T) {
	start, _, err := Month("2026-01")
	if err != nil {
		t.Fatal(err)
	}
	const path = "opendata-ajuntament.barcelona.cat/data/dataset/" + dataset + "/resource/00000000-0000-4000-8000-000000000001/download"
	p := snapshot.Pin{File: "2026_01Gen_XarxaSoroll_EqMonitor_Dades_1Min.zip", URL: "https://test:secret@" + path + "?token=redact#private", Catalogue: "https://datos.gob.es/es/catalogo/example?private"}
	m, err := describe(p, start)
	if err != nil || m.Input.URL != "https://"+path || m.Input.Catalogue != "https://datos.gob.es/es/catalogo/example" {
		t.Fatal("reference sanitization failed", err)
	}
	p.URL = "https://example.org/" + path
	_, err = describe(p, start)
	checkImportError(t, err, "unsupported_edition")
}
