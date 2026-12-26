package press

import (
	"strings"
	"testing"
)

func TestOCREqual(t *testing.T) {
	for _, tc := range []struct {
		query, term string
		want        bool
	}{
		{"vic", "vic", true}, {"vic", "v1c", false}, {"casa", "cosa", false},
		{"girona", "girna", true}, {"girona", "girrona", true}, {"girona", "girosa", true},
		{"girona", "giorma", false}, {"girona", "giorna", true},
		{"rambla", "rarnbla", true}, {"rarnbla", "rambla", true},
		{"diari", "cliari", true}, {"cliari", "diari", true}, {"weekly", "vveekly", true},
		{"barcelona", "barce1ona", true}, {"barcelona", "barcel0na", true},
		{"barcelona", "barcel9na", false}, {"barcelona", "barcel1ona", false},
		// In the same issue the OCR misread Barcelona in a dateline, while
		// barceloní is a correctly printed adjective in another column.
		{"barcelona", "barcklona", true}, {"barcelona", "barceloni", false},
		{"barceloni", "barcelona", false}, {"barcelona", "bnrcelolln", false},
		{"girona", "girone", false}, {"girona", "girana", true},
		{"barcelona", "barce10na", false}, {"barcelona", "barceiona", true},
		{"diari", "diar", true}, {"diari", "diaris", true}, {"diari", "diari5", false},
		{"1837", "1837", true}, {"1837", "1857", false}, {"18370906", "18370908", false},
		{"034308", "o34308", false}, {"diari1", "diari", false}, {"barce1ona", "barcelona", false},
		{"ёжевика", "ежевика", true}, {"ёжевика", "жёевика", true},
		{strings.Repeat("x", 32), strings.Repeat("x", 31), true},
		{strings.Repeat("x", 33), strings.Repeat("x", 32), false},
		{strings.Repeat("x", 33), strings.Repeat("x", 33), true},
	} {
		if got := ocrEqual(tc.query, tc.term); got != tc.want {
			t.Errorf("ocrEqual(%q, %q) = %t", tc.query, tc.term, got)
		}
	}
}

func TestOCRDistinctOccurrences(t *testing.T) {
	for _, tc := range []struct {
		query, mode, text string
		want              bool
	}{
		{"Barcelona", "all", "Lo públich barceloní", false},
		{"Barcelona", "all", "BARCKLONA", true},
		{"carrer carret", "all", "carres", false},
		{"carrer carret", "all", "carrer carrer", false}, // both occurrences are exact
		{"carrer carret", "all", "carres carrer", true},  // reassign the ambiguous first word
		{"carrer carret", "all", "carrer carres", true},
		{"carrer carret", "any", "carres", true},
		{"carrer carrer", "all", "carres", true}, // same distinct-word semantics as exact
		{"carrer carrer", "phrase", "carres", false},
		{"diari de girona", "phrase", "DIAR1 de Gírona", true},
		{"diari de girona", "phrase", "DIAR1 la Gírona", false},
		{"diari girona", "phrase", "DIAR1 de Gírona", false},
		{"diari girona", "phrase", "DIAR1" + strings.Repeat(".", 1024) + "Gírona", false},
		{"diari 1837", "all", "DIAR1 1857", false},
	} {
		f, err := makeFilter("", Request{Query: tc.query, Mode: tc.mode, OCR: true})
		if err != nil {
			t.Fatal(err)
		}
		_, _, ok, _ := f.matchOCR(tc.text)
		if ok != tc.want {
			t.Errorf("%s %q on %q: match = %t", tc.mode, tc.query, tc.text, ok)
		}
	}
}

func TestOCROriginalExcerpts(t *testing.T) {
	root := t.TempDir()
	text := "Número 3.\nGiro-\nna. Gir0na. Girnoa. Giroma. Girona."
	r := testImport(t, root, "text", text, 7)
	q := Request{Query: "Girona", Capture: r.CaptureID, Page: 7}
	check := func(hits, approx int, want []string) Hit {
		t.Helper()
		out, err := search(t.Context(), root, q)
		if err != nil || len(out.Rows) != 1 {
			t.Fatal(err, out)
		}
		h := out.Rows[0]
		if h.Hits != hits || h.ApproximateHits != approx || len(h.Excerpts) != len(want) {
			t.Fatal(h)
		}
		for i, s := range want {
			e := h.Excerpts[i]
			if e.Match != s || text[e.Start:e.End] != s || e.Approximate != (s != "Girona" && s != "Giro-\nna") {
				t.Fatal(e)
			}
		}
		return h
	}
	check(2, 0, []string{"Giro-\nna", "Girona"})
	q.OCR = true
	first := check(5, 3, []string{"Giro-\nna", "Gir0na", "Girnoa"})
	if first.NextExcerpt == nil || *first.NextExcerpt != 3 || first.Excerpts[0].Line != 2 {
		t.Fatal(first)
	}
	q.ExcerptOffset = *first.NextExcerpt
	last := check(5, 3, []string{"Giroma", "Girona"})
	if last.NextExcerpt != nil {
		t.Fatal(last)
	}
	q.KeepBreaks = true
	q.ExcerptOffset = 0
	check(4, 3, []string{"Gir0na", "Girnoa", "Giroma"})
}

func TestOCRPhraseEvidence(t *testing.T) {
	f, err := makeFilter("", Request{Query: "la ciutat", Mode: "phrase", OCR: true})
	if err != nil {
		t.Fatal(err)
	}
	text := "La ciu-\ntat. La c1u-\ntat."
	n, x, ok, a := f.matchOCR(text)
	if !ok || n != 2 || a != 1 || len(x) != 2 || x[0].Approximate || !x[1].Approximate || x[1].Match != "La c1u-\ntat" || text[x[1].Start:x[1].End] != x[1].Match {
		t.Fatal(n, x, ok, a)
	}
}

// Index expansion includes adjacent token lengths at both limits. A posting
// shared by two similar words must still be checked against the source page.
func TestOCRIndexedLengths(t *testing.T) {
	root := t.TempDir()
	long := strings.Repeat("a", 31)
	testImport(t, root, "text", "diar "+long+"rn\fcarres\fcarres carrer", 1)
	if _, err := BuildIndex(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query             string
		page, approximate int
	}{
		{"diari " + long + "m", 1, 2},
		{"carrer carret", 3, 1},
	} {
		for _, index := range []string{"required", "scan"} {
			r, err := search(t.Context(), root, Request{Query: tc.query, Index: index, OCR: true})
			if err != nil || r.Total != 1 || r.Rows[0].Page != tc.page || r.Rows[0].ApproximateHits != tc.approximate {
				t.Fatal(tc.query, index, r, err)
			}
		}
	}
}
