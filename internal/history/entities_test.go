package history

import (
	"strings"
	"testing"
)

func TestEntityMatchAndSource(t *testing.T) {
	x := newEntityIndex(nil)
	for _, tc := range []struct{ field, text, want, code, basis, role string }{
		{"titles", "La Barcelona de principis del segle XX", "Barcelona", "08019", "official_name", "mention"},
		{"coverage", "Barcelona. Districte 10. Sant Martí", "Barcelona", "08019", "official_name", "coverage"},
		{"coverage", "Diagonal, Avinguda (Barcelona)", "Barcelona", "08019", "official_name", "coverage"},
		{"coverage", "Garcia Fària, Parc (Barcelona)", "Barcelona", "08019", "official_name", "coverage"},
		{"coverage", "Carrer de Girona (Barcelona)", "Barcelona", "08019", "official_name", "coverage"},
		{"coverage", "L’HOSPITALET DE LLOBREGAT", "L’HOSPITALET DE LLOBREGAT", "08101", "official_name", "coverage"},
		{"coverage", "Hospitalet de Llobregat, l'", "Hospitalet de Llobregat, l'", "08101", "alias", "coverage"},
		{"subjects", "Pla de Sant Cugat del Vallès", "Sant Cugat del Vallès", "08205", "official_name", "mention"},
		{"titles", "De Gerona a França", "Gerona", "17079", "alias", "mention"},
		{"titles", "Fotografías de Lérida", "Lérida", "25120", "alias", "mention"},
		{"titles", "Ciutat de Vic", "Vic", "08298", "official_name", "mention"},
		{"titles", "Plano-guia de Barcelona", "Barcelona", "08019", "official_name", "mention"},
		{"coverage", "Vilanova i la Geltrú", "Vilanova i la Geltrú", "08307", "official_name", "coverage"},
	} {
		e := x.extractEntities(tc.field, tc.text)
		if len(e) != 1 || e[0].Kind != "municipality" || e[0].Text != tc.want || e[0].Code != tc.code || e[0].Basis != tc.basis || e[0].Role != tc.role || e[0].Field != tc.field || e[0].Name == "" || e[0].URL != entityRegisterURL || e[0].AccessDate != entityRegisterDate {
			t.Errorf("%q => %+v", tc.text, e)
		}
	}
}

func TestEntityOrganizationScope(t *testing.T) {
	x := newEntityIndex(nil)
	for _, tc := range []struct{ field, text, want, role string }{
		{"creators", "Universitat de Barcelona. Arxiu Històric", "Universitat de Barcelona. Arxiu Històric", "creator"},
		{"creators", "Gerència d'Àrea d'Ecologia Urbana", "Gerència d'Àrea d'Ecologia Urbana", "creator"},
		{"publishers", "Ajuntament de Barcelona", "Ajuntament de Barcelona", "publisher"},
		{"publishers", "Arxiu Municipal de Barcelona", "Arxiu Municipal de Barcelona", "publisher"},
		{"publishers", "Biblioteca de Catalunya", "Biblioteca de Catalunya", "publisher"},
		{"creators", "Barcelona Cicle de l'Aigua, S.A.", "Barcelona Cicle de l'Aigua, S.A.", "creator"},
		{"subjects", "Universitat Autònoma de Barcelona", "Universitat Autònoma de Barcelona", "mention"},
		{"titles", "Actes de l’Ajuntament de Girona", "Ajuntament de Girona", "mention"},
		{"titles", "La Filmoteca de Catalunya celebra", "Filmoteca de Catalunya", "mention"},
		{"titles", "History of the University of Barcelona", "University of Barcelona", "mention"},
		{"titles", "Arxiu Històric de la Ciutat de Barcelona", "Arxiu Històric de la Ciutat de Barcelona", "mention"},
	} {
		got := x.extractEntities(tc.field, tc.text)
		if len(got) != 1 || got[0].Kind != "organization" || got[0].Code != "" || got[0].Text != tc.want || got[0].Role != tc.role || got[0].Field != tc.field || got[0].Basis != "organization_pattern" {
			t.Errorf("%q => %+v", tc.text, got)
		}
	}
	text := "L’Ajuntament de Barcelona presenta la mostra a Girona i a Lleida"
	e := x.extractEntities("titles", text)
	if len(e) != 3 || e[0].Kind != "organization" || e[1].Code != "17079" || e[2].Code != "25120" {
		t.Errorf("overlaps: %+v", e)
	}
}

func TestEntityNegativeContexts(t *testing.T) {
	x := newEntityIndex(append(append([]Municipality{}, reviewedMunicipalities...), Municipality{Name: "Roses", Code: "17152"}, Municipality{Name: "Pau", Code: "17128"}, Municipality{Name: "Garcia", Code: "43065"}))
	for _, tc := range []struct{ field, text string }{
		{"creators", "Girona, Joan"}, {"creators", "Joan de Barcelona"}, {"creators", "Pau Garcia"},
		{"publishers", "Barcelona"}, {"publishers", "Pau Garcia"}, {"rights", "Barcelona"},
		{"titles", "Pau Garcia"}, {"titles", "Roses al parc"}, {"subjects", "Roses"},
		{"coverage", "Província de Barcelona"}, {"subjects", "Barcelona (Province)"}, {"titles", "Província de Girona"},
		{"coverage", "Barcelonès"}, {"coverage", "Carrer de Girona"}, {"titles", "Barceloneta i GironaNord"},
		{"titles", "Mataró123"}, {"titles", "Badalonès"}, {"titles", "carrer de Barcelona"},
	} {
		if e := x.extractEntities(tc.field, tc.text); len(e) != 0 {
			t.Errorf("%q => %+v", tc.text, e)
		}
	}
	got := x.extractEntities("titles", "Concurs Internacional de Roses Noves de Barcelona")
	if len(got) != 1 || got[0].Code != "08019" {
		t.Errorf("false location from flowers: %+v", got)
	}
	if e := x.extractEntities("coverage", "Roses, Alt Empordà"); len(e) != 1 || e[0].Code != "17152" {
		t.Errorf("explicit place: %+v", e)
	}
}

func TestEntityStreetNamesAndLists(t *testing.T) {
	x := newEntityIndex(append(append([]Municipality{}, reviewedMunicipalities...), Municipality{Name: "Garcia", Code: "43065"}))
	for _, text := range []string{"Garcia Fària, Parc (Barcelona)", "Carrer de Girona (Barcelona)"} {
		if places := x.extractEntities("coverage", text); len(places) != 1 || places[0].Code != "08019" {
			t.Errorf("%s => %+v", text, places)
		}
	}
	if places := x.extractEntities("coverage", "Barcelona i Girona"); len(places) != 2 || places[0].Code != "08019" || places[1].Code != "17079" {
		t.Errorf("list => %+v", places)
	}
}

func TestEntityOptionalRegister(t *testing.T) {
	rows := []Municipality{{Name: "la Garriga", Code: "08088"}, {Name: "el Pont de Suert", Code: "25173"}}
	x := newEntityIndex(rows)
	for _, tc := range []struct{ text, code string }{{"Garriga, La", "08088"}, {"Pont de Suert", "25173"}, {"El Pont de Suert", "25173"}} {
		got := x.extractEntities("coverage", tc.text)
		if len(got) != 1 || got[0].Code != tc.code || got[0].Text != tc.text {
			t.Fatalf("%s: %+v", tc.text, got)
		}
	}
	if e := x.extractEntities("coverage", "Barcelona"); len(e) != 0 {
		t.Fatal("supplied register was silently extended")
	}
	conflict := newEntityIndex([]Municipality{{Name: "Test", Code: "00001"}, {Name: "Tést", Code: "00002"}})
	if e := conflict.extractEntities("coverage", "Test"); len(e) != 0 {
		t.Fatal("ambiguous code")
	}
}

func FuzzEntitySpans(f *testing.F) {
	x := newEntityIndex(nil)
	for _, s := range []string{"Barcelona", "l'Ajuntament de Barcelona", "Sant Cugat del Vallès", "", "🗺 Girona i Lleida"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, field := range []string{"titles", "coverage", "creators"} {
			tail := s
			for _, e := range x.extractEntities(field, s) {
				_, rest, ok := strings.Cut(tail, e.Text)
				if e.Text == "" || !ok {
					t.Fatalf("span missing or overlapping: %q, %+v", s, e)
				}
				tail = rest
			}
		}
	})
}

func TestEntityOrganizationVariants(t *testing.T) {
	x := newEntityIndex(nil)
	for _, pair := range organizationPairs {
		for _, names := range [][2]string{{pair.name, pair.variant}, {pair.variant, pair.name}} {
			e := x.extractEntities("titles", "Memòria de "+names[0])
			if len(e) != 1 || e[0].Kind != "organization" || e[0].Text != names[0] {
				t.Fatalf("organization matcher lost %q: %+v", names[0], e)
			}
			found := false
			for _, v := range organizationVariants(names[0]) {
				if v.Name == names[1] && v.Text == names[0] && (v.Basis == pair.basis || pair.basis == "former_name" && names[0] == pair.variant && v.Basis == "current_name") && v.URL == pair.url && v.AccessDate != "" && v.Kind == "organization" {
					found = true
				}
			}
			if !found {
				t.Errorf("missing variant %v", names)
			}
		}
	}
	for _, s := range []string{"Biblioteca Central", "Institut Cartogràfic de Catalunya", "Institut Cartogràfic i Geològic de Catalunya", "UB", "UPC", "Universitat de Barcelona. Arxiu Històric", "Ajuntament de Barcelona /"} {
		if v := organizationVariants(s); len(v) > 0 {
			t.Errorf("ambiguous %q: %+v", s, v)
		}
	}
}
