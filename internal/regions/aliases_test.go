package regions

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

func TestCityAliasSelection(t *testing.T) {
	paths, err := filepath.Glob("../packs/catalonia/*.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw [][]byte
	for _, path := range append(paths, "../packs/barcelona.json") {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, b)
	}
	lib, err := DecodeAll(raw)
	if err != nil {
		t.Fatal(err)
	}
	aliases, err := cityAliases(lib)
	if err != nil || len(lib) != 15 || len(aliases) != 54 {
		t.Fatalf("expected 54 aliases across 15 regional packs: %v", err)
	}
	for in, want := range map[string]string{"Gerona": "girona", "Lérida": "lleida", "Жироне": "girona", "Барселоне": "barcelona", "L'Hospitalet": "l-hospitalet-de-llobregat", "Вике": "vic"} {
		key := catalog.CityKey(in)
		if aliases[key] != want {
			t.Errorf("%s not bound to %s", in, want)
		}
		if catalog.CitySlug(in) != key || catalog.CitySlug(want) != want {
			t.Errorf("decoding packs changed active city lookup for %s", in)
		}
	}
	if catalog.CitySlug("Mataró") != "mataro" {
		t.Fatal("accent folding requires a pack")
	}
}

func TestCityAliasRejections(t *testing.T) {
	vic, err := os.ReadFile("../packs/catalonia/vic.json")
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.ReadFile("../../examples/xema-points.json")
	if err != nil {
		t.Fatal(err)
	}
	with := func(s string) []byte {
		return bytes.Replace(other, []byte(`"version":`), []byte(`"city_aliases":`+s+`,"version":`), 1)
	}
	for _, raw := range []string{`null`, `"one"`, `[""]`, `["  leading"]`, `["..."]`, `["bad\nname"]`, `["north-town","Nórth town"]`, `["Barcelona"]`, `["Víc"]`, `["08298"]`, `["Вике"]`, `["` + strings.Repeat("x", 161) + `"]`} {
		for _, docs := range [][][]byte{{vic, with(raw)}, {with(raw), vic}} {
			if got, err := DecodeAll(docs); err == nil || got != nil {
				t.Fatalf("bad or conflicting alias accepted: %s", raw)
			}
		}
	}
}
