package directory

import (
	"errors"
	"os"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

func TestNoImplicitDirectory(t *testing.T) {
	dir := New(nil)
	list, err := dir.Cities(t.TempDir(), CitiesRequest{})
	if err != nil || list.Default != "" || list.Cities == nil || len(list.Cities) != 0 {
		t.Fatal("a provider with no packs must return an explicit empty list")
	}
	_, err = dir.Discover(t.TempDir(), Search{City: "barcelona"})
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != "no_packs" {
		t.Fatalf("expected no_packs, got %v", err)
	}
}

func TestDirectorySelection(t *testing.T) {
	var raw [][]byte
	for _, city := range []string{"vic", "girona"} {
		data, err := os.ReadFile("../packs/catalonia/" + city + ".json")
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, data)
	}
	lib, err := regions.DecodeAll(raw)
	if err != nil {
		t.Fatal(err)
	}
	dir := New(lib)
	root := t.TempDir()
	cities, err := dir.Cities(root, CitiesRequest{})
	if err != nil || len(cities.Cities) != 2 || cities.Default != "vic" || cities.Cities[0].Code != "08298" || cities.Cities[1].City != "girona" {
		t.Fatalf("unrequested cities or ordering: %v %v", cities, err)
	}
	for _, city := range cities.Cities {
		if city.Sources == 0 || city.Installed != 0 {
			t.Fatal("metadata must not count as installed sources")
		}
	}
	first, err := dir.Discover(root, Search{Limit: 1})
	if err != nil || first.City != "vic" || first.Next == "" || len(first.Matches) != 1 {
		t.Fatalf("expected paginated default city, got %v", err)
	}
	if _, err := dir.Discover(root, Search{City: "barcelona"}); err == nil {
		t.Fatal("unconfigured city accepted")
	}
	if _, err := New([]regions.Pack{lib[1]}).Discover(root, Search{Limit: 1, Cursor: first.Next}); err == nil {
		t.Fatal("cursor reused across selections")
	}
	alt, err := dir.Discover(root, Search{City: "Gerona"})
	if err != nil || alt.City != "girona" {
		t.Fatal("city alias failed", err)
	}
	again, err := dir.Discover(root, Search{Limit: 1})
	if err != nil || again.City != "vic" || again.Next != first.Next {
		t.Fatal("default city changed after a query")
	}
}

func TestCityNameDoesNotShadowSlug(t *testing.T) {
	dir := New([]regions.Pack{{City: "north", Name: "Centro"}, {City: "south", Name: "Centro"}})
	if _, ok := dir.selectCity("Centro"); ok {
		t.Fatal("ambiguous display name used pack order")
	}
	if p, ok := dir.selectCity("south"); !ok || p.City != "south" {
		t.Fatal("explicit slug was ignored")
	}
}
