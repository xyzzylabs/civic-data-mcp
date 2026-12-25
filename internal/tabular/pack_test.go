package tabular

import (
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestStrictPackRecords(t *testing.T) {
	p := &snapshot.Profile{City: "example", Title: "Test", Columns: []string{"id", "amount", "enabled", "comment"}, KeyColumns: []string{"id"}}
	m := snapshot.Manifest{Input: snapshot.Pin{File: "input.json"}, Profile: p}
	row := `[{"id":"0001","amount":123456789012345678.01,"enabled":false,"comment":null}]`
	index, err := scan(m, []byte(row), func(cells []string) error {
		if cells[0] != "0001" || cells[1] != "123456789012345678.01" || cells[2] != "false" || cells[3] != "" {
			t.Fatal(cells)
		}
		return nil
	})
	if err != nil || index.Rows != 1 || index.Empty[3] != 1 {
		t.Fatal(err, index)
	}
	for _, bad := range []string{
		`[{"id":"1","amount":1,"enabled":true}]`,
		`[{"id":"1","amount":1,"enabled":true,"comment":[]}]`,
		`[{"id":"1","amount":1,"enabled":true,"comment":"x","extra":false}]`,
		`[{"id":"1","id":"2","amount":1,"enabled":true,"comment":"x"}]`,
		`[{"id":null,"amount":1,"enabled":true,"comment":"x"}]`, row + row,
	} {
		if _, err := scan(m, []byte(bad), nil); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestMunicipalRows(t *testing.T) {
	p := &snapshot.Profile{City: "girona", Title: "Readings", Columns: []string{"city", "day"}, RequiredValues: map[string]string{"city": "17079"}, Date: "day"}
	m := snapshot.Manifest{Input: snapshot.Pin{File: "air.csv"}, Profile: p, DeclaredMonth: "2025-04"}
	for _, v := range []struct {
		row string
		ok  bool
	}{
		{"17079,2025-04-18T00:00:00.000", true},
		{"17079,2025-04-30", true},
		{"08019,2025-04-30", false},
		{"17079,2025-04-31", false},
		{"17079,2025-05-01", false},
		{"17079,2025-04-01T04:30:00.000", false},
		{"17079,", false},
	} {
		_, err := scan(m, []byte("city,day\n"+v.row+"\n"), nil)
		if (err == nil) != v.ok {
			t.Fatal(v, err)
		}
	}
	p.RequiredValues = map[string]string{"not_a_column": "17079"}
	if ValidateProfile(m.Input.File, p) == nil {
		t.Fatal("accepted invalid mapping")
	}
}
