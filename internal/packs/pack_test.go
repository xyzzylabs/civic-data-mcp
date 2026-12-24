package packs

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestReviewedPacks(t *testing.T) {
	for _, file := range []string{"", "../../examples/xema-points.json", "../../examples/counter-directory.json"} {
		p, err := Load(file)
		if err != nil {
			t.Fatal(err)
		}
		if file == "" && len(p.Sources) != 61 {
			t.Fatal("missing source")
		}
	}
}

func TestRejectInvalidPack(t *testing.T) {
	b, err := os.ReadFile("../../examples/xema-points.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		{`"version":`, `"version":"civic-pack/v1","Version":`},
		{`"version":`, `"v":`},
		{`"city": "barcelona"`, `"city": "../other"`},
		{`xema-points.json`, `../outside.json`},
		{`"longitude": "longitud"`, `"longitude":"latitud"`},
		{`"latitude": "latitud"`, `"latitude":"missing"`},
		{`https://`, `http://`},
		{`https://`, `https://user:pass@`},
		{`?$select`, `?token=secret&$select`},
		{`"dataset_id": "pack:barcelona:xema-points"`, `"dataset_id":"nzvn-apee"`},
	} {
		body := strings.Replace(string(b), change[0], change[1], 1)
		if _, err := decode(strings.NewReader(body)); err == nil {
			t.Errorf("accepted %v", change)
		}
	}
	if _, err := decode(bytes.NewReader(append(b, b...))); err == nil {
		t.Error("trailing document")
	}
}

func TestEmptyOptionalFields(t *testing.T) {
	b, err := os.ReadFile("../../examples/xema-points.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err = json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	profile := raw["sources"].([]any)[0].(map[string]any)["profile"].(map[string]any)
	profile["aliases"] = map[string]any{}
	profile["key_columns"] = []string{}
	b, err = json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	p, err := decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	pr := p.Sources[0].Profile
	if pr.Aliases != nil || pr.KeyColumns != nil {
		t.Fatal("empty fields cannot match their own manifest")
	}
}
