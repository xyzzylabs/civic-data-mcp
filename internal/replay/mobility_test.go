package replay

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/gauges"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/traffic"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/flows"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func mobilityPins(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	var inputs []snapshot.Pin
	for name, s := range files {
		b := []byte(s)
		check(t, os.WriteFile(filepath.Join(dir, name), b, 0600))
		inputs = append(inputs, snapshot.Pin{File: name, SHA256: snapshot.Hash(b), Synthetic: true})
	}
	data, err := json.Marshal(map[string]any{"access_date": "2026-12-18", "inputs": inputs})
	check(t, err)
	pins := filepath.Join(dir, "pins.json")
	check(t, os.WriteFile(pins, data, 0600))
	return pins
}

func flowRequest(t *testing.T, root string) flows.Request {
	t.Helper()
	dir := t.TempDir()
	b, err := os.ReadFile("../../examples/flows/full-inputs.json")
	check(t, err)
	var m flows.Manifest
	check(t, json.Unmarshal(b, &m))
	m.Synthetic = true
	var trip bytes.Buffer
	w := gzip.NewWriter(&trip)
	_, err = w.Write([]byte("fecha|periodo|origen|destino|distancia|actividad_origen|actividad_destino|estudio_origen_posible|estudio_destino_posible|residencia|renta|edad|sexo|viajes|viajes_km\n20240401|00|0801901|0801901|0.5-2|casa|frecuente|no|no|08|10-15|NA|NA|0|0\n"))
	check(t, err)
	check(t, w.Close())
	put := func(name string, a *flows.Artifact, b []byte) {
		check(t, os.WriteFile(filepath.Join(dir, name), b, 0600))
		a.Bytes = int64(len(b))
		a.ObjectBytes = a.Bytes
		a.SHA256 = snapshot.Hash(b)
		a.ETag = strings.Repeat("a", 32)
	}
	put("trips.csv.gz", &m.Trips, trip.Bytes())
	put("crosswalk.csv", &m.Crosswalk, []byte("seccion_ine|distrito_ine|municipio_ine|distrito_mitma|municipio_mitma|gau_mitma\n0801901001|0801901|08019|0801901|08019|Example\n"))
	put("names.csv", &m.Names, []byte("ID|name\n0801901|One\n"))
	put("discarded.csv", &m.Discarded, []byte("fecha|zona\n"))
	b, err = json.Marshal(m)
	check(t, err)
	manifest := filepath.Join(dir, "inputs.json")
	check(t, os.WriteFile(manifest, b, 0600))
	v, err := flows.Import(t.Context(), root, manifest, dir)
	check(t, err)
	return v.Evidence.Query
}

func verifyMobilitySchema(t *testing.T, name string, b []byte) {
	t.Helper()
	for _, tool := range service.Tools {
		if tool.Name != name {
			continue
		}
		schema, err := tool.Output.Resolve(nil)
		check(t, err)
		var v any
		check(t, json.Unmarshal(b, &v))
		check(t, schema.Validate(v))
		return
	}
	t.Fatal("missing tool", name)
}

func TestMobilityReplay(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	flow := flowRequest(t, root)
	gp := mobilityPins(t, dir, map[string]string{
		"2024_aforament_descripcio.csv":   "Id_aforament,Desc_aforament,Codi_tipus_aforament,Desc_tipus_aforament,Num_carrils,Codi_districte,Codi_Barri,Codi_tipus_equip_mesura,Desc_tipus_equip_mesura,Longitud,Latitud,X_ETRS89,Y_ETRS89\n001,A,2,Bicis,1,1,1,1,Espira,2.17,41.39,0,0\n",
		"2024_aforament_detall_valor.csv": "Any,Id_aforament,Mes,Codi_tipus_dia,Desc_tipus_dia,Valor_IMD\n2024,001,04,1,dilluns,0\n",
	})
	g, err := gauges.Import(t.Context(), root, gp, dir, "2024-04")
	check(t, err)
	g.Request.Limit = 0 // omit, forcing normalization before issuing the evidence ID
	const name = "2024_04_Abril_ITINERARIS_ITINERARIS.csv"
	a, ok := tabular.Adapter(name)
	if !ok {
		t.Fatal(name)
	}
	start, _, err := snapshot.Month("2024-04", "Europe/Madrid")
	check(t, err)
	m, err := a.Describe(snapshot.Pin{File: name, Synthetic: true}, start)
	check(t, err)
	tp := mobilityPins(t, dir, map[string]string{
		name:              "idTram,infoDisponible,data,tempsActual,tempsPrevist,tempsRecorregutFutur,factorReferenciaActual,tendencia\n1,1,20240401020300,133,999,1,1,2\n",
		"traffic553.json": fmt.Sprintf(`{"success":true,"result":{"id":%q,"resources":[{"id":%q,"name":%q,"format":"CSV"}],"extras":[{"key":"04.tempsActual","value":"Temps actual en segons"},{"key":"02.infoDisponible","value":"0 = no disponible / 1 = disponible"}]}}`, m.DatasetID, m.DistributionID, name),
	})
	travel, err := traffic.Import(t.Context(), root, tp, dir, name)
	check(t, err)
	for _, test := range []struct {
		tool, field, folder, path string
		q                         any
		deps                      int
	}{
		{"read_mobility_flows", "mobility_flows", "flows", flow.SnapshotID + "/discarded.csv", flow, 5},
		{"read_mobility_gauges", "mobility_gauges", "gauges", g.Request.ProfileID + "/source.csv", g.Request, 6},
		{"read_traffic", "traffic", "traffic", travel.MetadataID + "/source.json", travel, 6},
	} {
		t.Run(test.tool, func(t *testing.T) {
			b, err := json.Marshal(test.q)
			check(t, err)
			value, err := run(root, "", test.tool, b)
			check(t, err)
			body, err := json.Marshal(value)
			check(t, err)
			verifyMobilitySchema(t, test.tool, body)
			var key service.Lookup
			check(t, json.Unmarshal(body, &key))
			if !strings.HasPrefix(key.EvidenceID, "mob1."+test.tool+".") {
				t.Fatal("missing locator")
			}
			path := filepath.Join(t.TempDir(), "one.zip")
			out, err := Export(root, "", test.tool, b, path)
			check(t, err)
			if out.Dependencies != test.deps || out.ResponseSHA256 != snapshot.Hash(body) {
				t.Fatal(out)
			}
			fresh := filepath.Join(t.TempDir(), "new")
			restored, err := Restore(fresh, path, out.ArchiveSHA256)
			check(t, err)
			if restored != out {
				t.Fatal("round-trip changed the receipt")
			}
			entries, err := os.ReadDir(fresh)
			check(t, err)
			if len(entries) != 1 || entries[0].Name() != test.folder {
				t.Fatal("unrelated inputs copied")
			}
			receipt, err := service.GetEvidence(fresh, key)
			check(t, err)
			encoded, err := json.Marshal(receipt)
			check(t, err)
			verifyMobilitySchema(t, "get_evidence", encoded)
			var obj map[string]json.RawMessage
			check(t, json.Unmarshal(encoded, &obj))
			if !bytes.Equal(obj[test.field], body) || obj["source"] != nil || receipt.EvidenceID != key.EvidenceID || !strings.HasSuffix(key.EvidenceID, receipt.ResultSHA256) {
				t.Fatal("mobility result did not replay")
			}
			for _, id := range []string{key.EvidenceID[:len(key.EvidenceID)-64] + strings.Repeat("0", 64), strings.Replace(key.EvidenceID, test.tool, "capture_portal", 1), "mob1.bad", "mob1." + test.tool + ".!.invalid"} {
				if _, err := service.GetEvidence(fresh, service.Lookup{EvidenceID: id}); err == nil {
					t.Fatal("accepted altered ID")
				}
			}
			source := filepath.Join(fresh, test.folder, test.path)
			check(t, os.Chmod(source, 0600))
			check(t, os.WriteFile(source, []byte("changed"), 0600))
			if _, err := service.GetEvidence(fresh, key); err == nil {
				t.Fatal("accepted altered input")
			}
		})
	}
}

func TestFlowRebuildRejectsSelfConsistentIndex(t *testing.T) {
	root := t.TempDir()
	q := flowRequest(t, root)
	dir := filepath.Join(root, "flows", q.SnapshotID)
	path := filepath.Join(dir, "index.json")
	data, err := os.ReadFile(path)
	check(t, err)
	altered := bytes.Replace(data, []byte(`"name":"One"`), []byte(`"name":"Two"`), 1)
	if bytes.Equal(data, altered) {
		t.Fatal("fixture not altered")
	}
	check(t, os.WriteFile(path, altered, 0600))
	q.SnapshotID = snapshot.Hash(altered)
	check(t, os.Rename(dir, filepath.Join(root, "flows", q.SnapshotID)))
	request, err := json.Marshal(q)
	check(t, err)
	archive := filepath.Join(t.TempDir(), "false.zip")
	s, err := Export(root, "", "read_mobility_flows", request, archive)
	check(t, err)
	fresh := filepath.Join(t.TempDir(), "new")
	if _, err := Restore(fresh, archive, s.ArchiveSHA256); err == nil || !strings.Contains(err.Error(), "fresh build") {
		t.Fatal("expected independent rebuild failure", err)
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatal("partial store visible")
	}
}

func TestMobilityReplayPaths(t *testing.T) {
	id := strings.Repeat("1", 64)
	full := "flows/" + id + "/trips.csv.gz"
	if !validPath(full) || fileLimit(full) != flows.MaxTripBytes || fileLimit(full+".prefix") != maxFile {
		t.Fatal("bad MITMS size exception")
	}
	for _, p := range []string{"flows/../trips.csv.gz", "flows/" + id + "/other.csv", "traffic/" + id + "/source.ics", "gauges/" + id + "/source.json", "traffic/" + id + "/trips.csv.gz", "flows/" + id + "/../trips.csv.gz"} {
		if validPath(p) || fileLimit(p) != maxFile {
			t.Fatal(p)
		}
	}
}
