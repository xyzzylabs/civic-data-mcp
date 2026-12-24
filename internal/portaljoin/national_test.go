package portaljoin

import "testing"

func TestNationalFieldMeanings(t *testing.T) {
	m := table{scope: Scope{Portal: "sepe"}, fields: []Field{{Name: "municipality_code"}}, rows: []Row{{"municipality_code": "08019"}, {"municipality_code": "28079"}}}
	axis := municipalityAxis(m)
	if axis.Selected == nil || axis.Selected.Kind != "ine5" || axis.Selected.Valid != 1 {
		t.Fatal(axis)
	}
	m.scope.Portal = "other"
	if municipalityAxis(m).Selected != nil {
		t.Fatal("unreviewed generic identifier")
	}
	p := table{scope: Scope{Portal: "miteco", DatasetID: "estaciones-terrestres"}, fields: []Field{{Name: "latitude"}, {Name: "lng"}, {Name: "longitude"}}, rows: []Row{{"latitude": 41.2, "lng": 1.1, "longitude": 2.1}}}
	spatial := spatialAxis(p)
	if spatial.Selected == nil || spatial.Selected.Fields[1] != "longitude" || p.fields[1].Name != "lng" {
		t.Fatal(spatial)
	}
	p.fields = p.fields[:2]
	if spatialAxis(p).Selected != nil {
		t.Fatal("LNG price treated as longitude")
	}
}
