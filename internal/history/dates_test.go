package history

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDateSpans(t *testing.T) {
	for _, c := range []struct{ text, start, end, precision string }{
		{"1909", "1909-01-01", "1909-12-31", "year"},
		{"1928-01-01", "1928-01-01", "1928-01-01", "day"},
		{"1988-02", "1988-02-01", "1988-02-29", "month"},
		{"09-1986", "1986-09-01", "1986-09-30", "month"},
		{"27/02/2001", "2001-02-27", "2001-02-27", "day"},
		{"26 de juliol de 1910", "1910-07-26", "1910-07-26", "day"},
		{"21 d’agost de 1909", "1909-08-21", "1909-08-21", "day"},
		{"1 d'agost de 1909", "1909-08-01", "1909-08-01", "day"},
		{"1r de març de 1909", "1909-03-01", "1909-03-01", "day"},
		{"01 Gener 1928", "1928-01-01", "1928-01-01", "day"},
		{"29 febrero 2000", "2000-02-29", "2000-02-29", "day"},
		{"septiembre de 1974", "1974-09-01", "1974-09-30", "month"},
		{"enero 1972", "1972-01-01", "1972-01-31", "month"},
		{"July 4, 1920", "1920-07-04", "1920-07-04", "day"},
		{"14 juillet 1789", "1789-07-14", "1789-07-14", "day"},
		{"1939-1945", "1939-01-01", "1945-12-31", "range"},
		{"1904 – 1915", "1904-01-01", "1915-12-31", "range"},
		{"entre 1936 i 1939", "1936-01-01", "1939-12-31", "range"},
		{"entre 1936 y 1939", "1936-01-01", "1939-12-31", "range"},
		{"1936/1939", "1936-01-01", "1939-12-31", "range"},
		{"1940 a 1942", "1940-01-01", "1942-12-31", "range"},
		{"1937-01-01/1938-04-02", "1937-01-01", "1938-04-02", "range"},
		{"1909-07-26 – 1909-08-02", "1909-07-26", "1909-08-02", "range"},
		{"26 al 31 de juliol de 1909", "1909-07-26", "1909-07-31", "range"},
		{"26 de juliol al 2 d’agost de 1909", "1909-07-26", "1909-08-02", "range"},
		{"juny a setembre de 1909", "1909-06-01", "1909-09-30", "range"},
		{"2002 oct 9-15", "2002-10-09", "2002-10-15", "range"},
		{"2002 oct 30 - nov 5", "2002-10-30", "2002-11-05", "range"},
		{"anys 1930", "1930-01-01", "1939-12-31", "decade"},
		{"1940s", "1940-01-01", "1949-12-31", "decade"},
		{"segle XX", "1901-01-01", "2000-12-31", "century"},
		{"siglo XIX", "1801-01-01", "1900-12-31", "century"},
	} {
		t.Run(c.text, func(t *testing.T) {
			v := extractDates("titles", "Obra: "+c.text+". AHCB")
			if len(v) != 1 || v[0] != (Date{Field: "titles", Text: c.text, Role: "mention", Start: c.start, End: c.end, Precision: c.precision}) {
				t.Errorf("%+v", v)
			}
		})
	}
}

func TestDateFalsePositives(t *testing.T) {
	for _, s := range []string{"EFG1914", "AHCB:1912", "1911 x 1080", "123-1976", "AHCB-1909", "AHCB_1909", "ref. 1729", "núm. 1941", "expedient 2010/12", "Monestir de Sant Pere de Rodes (1749)", "Mataró (0161)", "portal/1931.jpg", "ISBN 1234567890", "123456789", "2400 x 1900 mm", "p. 1910", "2020-03-18T10:26:32Z", "2025-03-31 13:15:39", "31 de febrer de 1920", "29/02/1900", "1980-13-25", "1900-02-29", "1936-1931", "s. IIII", "segle XIXa"} {
		if v := extractDates("titles", s); len(v) > 0 {
			t.Errorf("%s returned %+v", s, v)
		}
	}
}
func TestDateRoles(t *testing.T) {
	for _, field := range []string{"identifier", "metadata_updated", "access_date", "capture_id"} {
		if len(extractDates(field, "1909-07-26")) > 0 {
			t.Fatal(field)
		}
	}
	for _, caption := range []string{"anys 1930-1939", "años 1936-1939"} {
		got := extractDates("titles", caption)
		if len(got) != 1 || got[0].Precision != "range" {
			t.Fatal(caption, got)
		}
	}

	v := extractPublishedDates([]string{"2014-03-31T08:24:26Z", "1928", "2014-03-31", "1972-01-01T00:00:00Z", "1972", "00/00/1983", "00/03/1986", "01/02/1987"})
	if len(v) != 5 || v[0].Text != "1928" || v[1].Text != "1972" || v[2].Precision != "year" || v[3].Precision != "month" || v[4].Start != "1987-02-01" {
		t.Fatal(v)
	}
	for _, d := range v {
		if d.Role != "published_date" || d.Field != "dates" {
			t.Fatal(d)
		}
	}
	v = extractDates("titles", "Fotos de 1909, 1910 i l’octubre de 1911")
	if len(v) != 3 || v[2].Start != "1911-10-01" {
		t.Fatal(v)
	}
}

// Optional local replay of a JSON array of metadata from search_archive.
func TestDateArchiveReplay(t *testing.T) {
	path := os.Getenv("CIVIC_HISTORY_DATE_FIXTURES")
	if path == "" {
		t.Skip("no local metadata fixture supplied")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Archive                           string
		Dates, Titles, Subjects, Coverage []string
	}
	if err = json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	summary := map[string]map[string]int{}
	for _, r := range rows {
		if r.Archive == "" {
			continue
		}
		if summary[r.Archive] == nil {
			summary[r.Archive] = map[string]int{}
		}
		counts := summary[r.Archive]
		counts["records"]++
		dates := extractPublishedDates(r.Dates)
		for field, values := range map[string][]string{"titles": r.Titles, "subjects": r.Subjects, "coverage": r.Coverage} {
			for _, s := range values {
				for _, d := range extractDates(field, s) {
					if !strings.Contains(s, d.Text) || field != d.Field || d.Role != "mention" || s == "EFG1914" || s == "Monestir de Sant Pere de Rodes (1749)" {
						t.Error(d)
					}
					dates = append(dates, d)
				}
			}
		}
		if len(dates) > 0 {
			counts["dated"]++
		}
		for _, d := range dates {
			counts[d.Role]++
			counts[d.Precision]++
			if _, err := time.Parse(time.DateOnly, d.Start); err != nil {
				t.Error(err)
			}
			if _, err := time.Parse(time.DateOnly, d.End); err != nil {
				t.Error(err)
			}
			if d.End < d.Start || strings.Contains(d.Text, "T00:00") {
				t.Error(d)
			}
		}
	}
	info, _ := json.Marshal(summary)
	t.Log(string(info))
}
