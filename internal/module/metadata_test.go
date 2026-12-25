package module

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExplicitMetadata(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := SelectPacks([]string{dir}); err == nil {
		t.Fatal("empty directory accepted")
	}
	z := write("z.json", `{"z":1}`)
	a := write("a.json", `{"a":1}`)
	write("unrelated.csv", "unused")
	files, err := SelectPacks([]string{dir})
	if err != nil || len(files) != 2 || files[0].Path != a || files[1].Path != z {
		t.Fatal("selection order", files, err)
	}
	if _, err = SelectPacks([]string{dir, z}); err == nil {
		t.Fatal("duplicate pack accepted")
	}
	raw, _ := json.Marshal(settings{Files: files, RegistrySHA256: packHash(files), Tools: []string{"doctor"}})
	t.Setenv(settingsKey, string(raw))
	caps := Capabilities{Packs: true, Host: true}
	rt, err := readRuntime(caps)
	if err != nil || len(rt.Packs) != 2 || rt.RegistrySHA256 != packHash(files) || len(rt.Tools) != 1 {
		t.Fatal(err)
	}
	if _, err = readRuntime(Capabilities{}); err == nil {
		t.Fatal("unnegotiated configuration accepted")
	}
	write("z.json", `{"z":2}`)
	if _, err = readRuntime(caps); err == nil {
		t.Fatal("changed pack accepted")
	}
	if packHash(files) == packHash([]PackSpec{files[1], files[0]}) {
		t.Fatal("order not bound")
	}
	bad := []string{"relative.json", write("null.json", "null"), write("blank.json", "   "), write("duplicate.json", `{"a":1,"a":2}`), write("big.json", strings.Repeat("x", maxPackSize+1))}
	link := filepath.Join(dir, "link.json")
	if os.Symlink(a, link) == nil {
		bad = append(bad, link)
	}
	for _, p := range bad {
		if _, err = SelectPacks([]string{p}); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
}
