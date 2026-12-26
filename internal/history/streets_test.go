package history

import "testing"

func TestRamblaFallbackBoundaries(t *testing.T) {
	x, err := newStreetIndex(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"Arbres a la Rambla del Poblenou", "Carrer Nou de la Rambla"} {
		for _, v := range x.extract("titles", text) {
			if v.Code == "034308" {
				t.Fatal(text, v)
			}
		}
	}
	for _, text := range []string{"La Rambla del Mitj", "La Rambla, Barcelona"} {
		if hits := x.extract("titles", text); len(hits) != 1 || hits[0].Code != "034308" {
			t.Fatal(text, hits)
		}
	}
}
