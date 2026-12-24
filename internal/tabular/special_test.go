package tabular

import (
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func rejectSpecial(t *testing.T, kind string, bad ...string) {
	t.Helper()
	for i, source := range bad {
		keys, rows, err := special(kind, []byte(source))
		if err == nil || keys != nil || rows != nil {
			t.Fatalf("%s accepted invalid input or returned partial records for case %d", kind, i)
		}
	}
}

func TestSpecialDistricts(t *testing.T) {
	const row = `{"Codi_Districte":"03","nom_districte":"Test","geometria_etrs89":"POLYGON ((10 0,20 0,30 10,10 0))","geometria_wgs84":"POLYGON ((2.1 41.3,2.2 41.4,2.1 41.4,2.1 41.3))"}`
	data := "[" + row + "]"
	columns, rows, err := special("districts", []byte(data))
	if err != nil || len(rows) != 1 || len(columns) != 6 || len(rows[0]) != len(columns) {
		t.Fatal(columns, rows, err)
	}
	r := rows[0]
	if r[0] != "03" || !strings.Contains(row, r[3]) || r[4] != `{"type":"Polygon","coordinates":[[[2.1,41.3],[2.2,41.4],[2.1,41.4],[2.1,41.3]]]}` || r[5] != `[2.1,41.3,2.2,41.4]` {
		t.Fatal(r)
	}
	const multi = "MULTIPOLYGON (((2.2 41.3,2.4 41.3,2.4 41.5,2.2 41.3), (2.31 41.32,2.32 41.32,2.32 41.33,2.31 41.32)), ((2.1 41.6,2.2 41.6,2.2 41.7,2.1 41.6)))"
	kind, polys, box, err := districtWKT(multi, true)
	if err != nil || kind != "MultiPolygon" || len(polys) != 2 || len(polys[0]) != 2 || box != [4]float64{2.1, 41.3, 2.4, 41.7} {
		t.Fatal(kind, polys, box, err)
	}
	rejectSpecial(t, "districts",
		data+" {}", data+" garbage", data[:len(data)-1], "[]", "["+row+","+row+"]",
		strings.Replace(data, `"03"`, `"03","Codi_Districte":"04"`, 1),
		strings.Replace(data, "nom_districte", "other", 1),
		strings.Replace(data, "2.1 41.3", "2.1 40.3", 1),
		strings.Replace(data, "2.1 41.3", "NaN 41.3", 1),
		strings.Replace(data, "2.1 41.3", "2.1 41.4", 1),
		strings.Replace(data, "POLYGON", "POINT", 1),
		strings.Replace(data, "10 0,", "10 0 0,", 1),
		strings.Replace(data, "10 0,", "10 0,15 5,", 1),
		strings.Replace(data, `"03"`, `"103"`, 1),
		strings.Replace(data, "2.2 41.4,", "", 1),
		strings.Replace(data, "))", ")", 1))
}

func TestSpecialLeague(t *testing.T) {
	const match = `{"MatchNumber":1,"RoundNumber":1,"DateUtc":"2024-04-04 22:30:00Z","Location":"Estadi & Test","HomeTeam":"Test","AwayTeam":"FC Barcelona","Group":null,"HomeTeamScore":0,"AwayTeamScore":null,"Winner":null}`
	page := func(raw string) string {
		return `<!DOCTYPE html><html><body><textarea rows="20">` + html.EscapeString(raw) + `</textarea></body></html>`
	}
	raw := "[" + match + "]"
	columns, rows, err := special("league", []byte(page(raw)))
	if err != nil || len(columns) != 10 || len(rows) != 1 || !slices.Equal(rows[0], []string{"1", "1", "2024-04-04 22:30:00Z", "Estadi & Test", "Test", "FC Barcelona", "", "0", "", ""}) {
		t.Fatal(columns, rows, err)
	}
	rejectSpecial(t, "league", raw, page("[]"), page("[1]"), page(raw)+page(raw), page("["+match+","+match+"]"),
		page(strings.Replace(raw, "2024-04-04", "2024-04-31", 1)),
		page(strings.Replace(raw, "FC Barcelona", "Other", 1)),
		page(strings.Replace(raw, "Estadi", "<script>", 1)),
		page(strings.Replace(raw, `"HomeTeamScore":0`, `"HomeTeamScore":-1`, 1)),
		page(strings.Replace(raw, `"Group":null`, `"Group":[]`, 1)),
		page(strings.Replace(raw, `"Winner":null`, `"Winner":null,"Winner":"Test"`, 1)),
		strings.Replace(page(raw), "</textarea>", "", 1),
		page(strings.Replace(raw, `"HomeTeamScore":0`, `"HomeTeamScore":"0"`, 1)))
}

func TestSpecialHolidays(t *testing.T) {
	const header = "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:Test\n"
	const event = `BEGIN:VEVENT
DTSTAMP:20260610T073314Z
UID:first
DTSTART;VALUE=DATE:20261231
DTEND;VALUE=DATE:20270101
SUMMARY:Example\, holi
 day
DESCRIPTION:Local: first\nsecond
END:VEVENT
`
	const footer = "END:VCALENDAR"
	const valid = header + event + footer
	columns, rows, err := special("holidays", []byte(strings.ReplaceAll(valid+"\n", "\n", "\r\n")))
	if err != nil || len(columns) != 6 || len(rows) != 1 || !slices.Equal(rows[0], []string{"20261231", "20270101", "Example, holiday", "Local: first\nsecond", "first", "20260610T073314Z"}) {
		t.Fatal(columns, rows, err)
	}
	rejectSpecial(t, "holidays", header+footer, header+event, header+event+event+footer,
		strings.Replace(valid, "20261231", "20260229", 1),
		strings.Replace(valid, "20270101", "20261231", 1),
		strings.Replace(valid, "UID:first", "UID:first\nUID:second", 1),
		strings.Replace(valid, "VALUE=DATE:20261231", "VALUE=DATE-TIME:20261231T000000Z", 1),
		strings.Replace(valid, "END:VEVENT", "RRULE:FREQ=YEARLY\nEND:VEVENT", 1),
		strings.Replace(valid, "END:VEVENT", "", 1),
		strings.Replace(valid, "2.0", "1.0", 1), valid+"\x00")
	rejectSpecial(t, "unknown", valid)
}

func TestSpecialPrivateExports(t *testing.T) {
	root := os.Getenv("CIVIC_SPECIAL_CACHE")
	if root == "" {
		t.Skip("set CIVIC_SPECIAL_CACHE for the local district, holiday and league checks")
	}
	for _, tc := range []struct {
		kind, file string
		n, columns int
	}{
		{"holidays", "calendarifestius_ca.ics", 28, 6},
		{"districts", "sources-2024/BarcelonaCiutat_Districtes.json", 10, 6},
		{"league", "sources-2024/liga2023.json", 38, 10},
		{"league", "sources-2024/liga2024.json", 38, 10},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(root, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			columns, rows, err := special(tc.kind, data)
			if err != nil || len(columns) != tc.columns || len(rows) != tc.n {
				t.Fatal(len(columns), len(rows), err)
			}
			maxBytes, multi := 0, 0
			for _, row := range rows {
				if len(row) != len(columns) {
					t.Fatal("inconsistent records")
				}
				if tc.kind == "districts" {
					if !json.Valid([]byte(row[4])) || !json.Valid([]byte(row[5])) {
						t.Fatal("invalid geographic representation")
					}
					if strings.Contains(row[4], "MultiPolygon") {
						multi++
					}
				}
				b, err := json.Marshal(row)
				if err != nil {
					t.Fatal(err)
				}
				maxBytes = max(maxBytes, len(b))
			}
			if tc.kind == "districts" && multi != 2 {
				t.Fatal(multi)
			}
			t.Logf("rows=%d max row bytes=%d", len(rows), maxBytes)
		})
	}
}
