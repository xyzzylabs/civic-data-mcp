package fileprobe

import (
	"regexp"
	"strings"
	"testing"
)

func TestRecordSamples(t *testing.T) {
	const feature = `{"type":"Feature","properties":{},"geometry":{"type":"Point","coordinates":[0,1]}}`
	const collection = `{"type":"FeatureCollection","features":[`
	const event = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:id-1\r\nDTSTART;VALUE=DATE:20240620\r\nEND:VEVENT\r\n"
	const calendar = event + "END:VCALENDAR\r\n"
	const cap = `<WMS_Capabilities><Capability><Layer><Name>sample</Name><Item>not a record</Item></Layer></Capability></WMS_Capabilities>`
	const csv = "\ufeffname;value\r\n\"a;\"\"b\r\n\r\nc\";0\r\n"
	reasonPattern := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	for _, tc := range []struct {
		name, kind, data string
		complete         bool
		level            string
		count            int
	}{
		{"csv multiline", "csv", csv + "d;1", true, "rows", 2},
		{"csv cut quoted", "csv", csv + "\"e\n", false, "rows", 1},
		{"csv cut rune", "csv", csv + "end;\xc3", false, "rows", 1},
		{"csv no newline", "csv", "a,b\n1,2", false, "structure", 0},
		{"csv header", "csv", "a,b\n", true, "empty", 0},
		{"csv invalid", "csv", "a,b\n1,2\n3\n", true, "review", 0},
		{"csv no values", "csv", "a,b\n , \n", true, "review", 0},
		{"csv markup", "csv", " <HTML>\nbody,body", true, "review", 0},
		{"csv error", "csv", "error,message\n403,denied\n", true, "review", 0},
		{"csv duplicate", "csv", "a,a\n1,2\n", true, "review", 0},
		{"declared Latin-1", "xml", "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><ENTITIES><ENTITY>caf\xe9</ENTITY></ENTITIES>", true, "rows", 1},
		{"undeclared Latin-1", "xml", "<ENTITIES><ENTITY>caf\xe9</ENTITY></ENTITIES>", true, "review", 0},
		{"unknown charset", "xml", "<?xml version=\"1.0\" encoding=\"X-FAKE\"?><rows><row>1</row></rows>", true, "review", 0},
		{"utf16 little header", "csv", "\xff\xfea\x00,\x00b\x00\n\x00", true, "empty", 0},
		{"utf16 big", "csv", "\xfe\xff\x00a\x00,\x00b\x00\n\x00x\x00,\x00y\x00\n", true, "rows", 1},
		{"utf16 partial", "csv", "\xff\xfea\x00,\x00b\x00\n", true, "review", 0},
		{"utf16 surrogate", "csv", "\xff\xfea\x00,\x00\x01\xd8x\x00\n\x00", true, "review", 0},
		{"attribute forecast", "xml", `<smc><prediccio idcomarca="9"><variable data="10-02-2024" tempmin="0" tempmax="8"/></prediccio></smc>`, true, "rows", 1},
		{"invalid forecast", "xml", `<smc><prediccio idcomarca="9"><variable data="31-02-2024" tempmin="0" tempmax="8"/></prediccio></smc>`, true, "structure", 0},
		{"forecast metadata", "xml", `<smc><variable data="10-02-2024" tempmin="0" tempmax="8"/></smc>`, true, "structure", 0},
		{"empty OAI list", "xml", `<?xml version='1.0' encoding='utf-8'?><ListRecords/>`, true, "empty", 0},
		{"incomplete OAI list", "xml", `<ListRecords/>`, false, "structure", 0},
		{"nested zones", "json", `{"result":{"ListaDUMS":{"ZonaDUM":[{"id":1}]}}}`, true, "rows", 1},
		{"locations", "json", `{"locations":[{"id":3}]}`, true, "rows", 1},
		{"methods", "json", `{"authentication_methods":[{"id":0}]}`, true, "rows", 1},
		{"selections", "json", `{"Seleccions":[{"name":"a"}]}`, true, "rows", 1},
		{"json array", "json", `[{"a":0},{"a":false}]`, true, "rows", 2},
		{"json cut", "json", `[{"a":1},{"a":`, false, "rows", 1},
		{"json broken", "json", `[{"a":1},{"a":`, true, "review", 0},
		{"json envelope", "json", `{"success":true,"result":{"fields":[{}],"records":[{"a":1}]}}`, true, "rows", 1},
		{"json nested prefix", "json", `{"data":{"stations":[{"a":1},`, false, "rows", 1},
		{"json duplicate", "json", `{"rows":[{"a":1,"a":2}]}`, true, "review", 0},
		{"json empty", "json", `{"data":[]}`, true, "empty", 0},
		{"json array only", "json", `{"items":[{"x":`, false, "structure", 0},
		{"json null", "json", `[null]`, true, "review", 0},
		{"json failure", "json", `{"success":false,"records":[{"x":1}]}`, true, "review", 0},
		{"json failed row", "json", `[{"detail":"forbidden","status":403,"title":"denied"}]`, true, "review", 0},
		{"json row errors", "json", `[{"errors":["failed"],"title":"denied"}]`, true, "review", 0},
		{"json error", "json", `{"records":[],"error":{"message":"x"}}`, true, "review", 0},
		{"json trailing", "json", `[{"x":1}] {}`, true, "review", 0},
		{"json ambiguous", "json", `{"data":[],"items":[]}`, true, "review", 0},
		{"json features", "json", collection + feature + `]}`, true, "rows", 1},
		{"geojson cut", "geojson", collection + feature + `,{"type"`, false, "rows", 1},
		{"geojson wrong shape", "geojson", `{"records":[]}`, true, "review", 0},
		{"geojson no feature", "geojson", collection + `{"a":1}]}`, true, "review", 0},
		{"geojson wrong coordinates", "geojson", collection + strings.Replace(feature, "[0,1]", `["bad"]`, 1) + `]}`, true, "review", 0},
		{"geojson wrong container", "json", `{"type":"FeatureCollection","data":[{"a":1}]}`, true, "review", 0},
		{"xml record", "xml", `<rows><row><id>1</id></row></rows>`, true, "rows", 1},
		{"xml truncated", "xml", `<rows><row><id>1</id></row><row><id>2`, false, "rows", 1},
		{"xml incomplete", "xml", `<rows><row>1</row>`, true, "review", 0},
		{"xml forecast", "xml", `<root><prediccion><dia><temp>0</temp></dia></prediccion></root>`, true, "rows", 1},
		{"xml unrecognized", "xml", `<root><meta><id>1</id></meta></root>`, true, "structure", 0},
		{"xml empty", "xml", `<rows/>`, true, "empty", 0},
		{"xml unknown member", "xml", `<rows><unknown>1</unknown></rows>`, true, "structure", 0},
		{"xml bogus row", "xml", `<rows><row/></rows>`, true, "review", 0},
		{"xml directive", "xml", `<!DOCTYPE rows><rows/>`, true, "review", 0},
		{"xml error", "xml", `<?xml version="1.0"?><ExceptionReport><item>not found</item></ExceptionReport>`, true, "review", 0},
		{"wms", "wms", cap, true, "structure", 0},
		{"wfs xml", "xml", "<WFS_Capabilities><FeatureType><Item>metadata</Item></FeatureType></WFS_Capabilities>", true, "structure", 0},
		{"xml error item", "xml", "<items><item>Access denied</item></items>", true, "review", 0},
		{"wms xml", "xml", cap, true, "structure", 0},
		{"wrong service", "wmts", cap, true, "review", 0},
		{"wmts", "wmts", `<Capabilities xmlns="http://www.opengis.net/wmts/1.0"><Contents><Layer>`, false, "structure", 0},
		{"wms error", "wms", `<ServiceExceptionReport/>`, true, "review", 0},
		{"ics event", "ics", calendar, true, "rows", 1},
		{"ics cut", "ics", event + "BEGIN:VEVENT\r\nUID:id-2", false, "rows", 1},
		{"ics header", "ics", "BEGIN:VCALENDAR\n", false, "structure", 0},
		{"ics truncated", "ics", event, true, "review", 0},
		{"ics no uid", "ics", strings.Replace(calendar, "UID:id-1", "UID:", 1), true, "review", 0},
		{"ics invalid date", "ics", strings.Replace(calendar, "20240620", "20241399", 1), true, "review", 0},
		{"ics empty", "ics", "BEGIN:VCALENDAR\nEND:VCALENDAR", true, "empty", 0},
		{"plain", "txt", "A passage, with commas.\nAnother passage.\n", true, "structure", 0},
		{"txt errors", "txt", "503 Service unavailable", true, "review", 0},
		{"markup", "txt", "\ufeff <head>Title</head>", true, "review", 0},
		{"binary", "txt", "x\x00", true, "review", 0},
		{"blank", "txt", " ", true, "review", 0},
		{"unsupported", "xlsx", "x", true, "review", 0},
		{"prefix limit", "txt", strings.Repeat("x", 128<<10+1), false, "review", 0},
		{"complete limit", "txt", strings.Repeat("x", 2<<20+1), true, "review", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, n, r := Records([]byte(tc.data), tc.kind, tc.complete)
			if l != tc.level || n != tc.count || !reasonPattern.MatchString(r) {
				t.Fatalf("got %s %d (%s), want %s %d", l, n, r, tc.level, tc.count)
			}
		})
	}
}

// A cut can fall anywhere, including inside the next multibyte character,
// escaped field, separator or closing tag. Only closed records are counted.
func TestRecordPrefixCuts(t *testing.T) {
	for _, tc := range []struct{ kind, first, next, end string }{
		{"csv", "id,note\n1,one\n", "2,\"A\n\"\"é\"\"\"\r\n", ""},
		{"json", `{"records":[{"id":1}`, `,{"id":2,"note":"é"}`, `]}`},
		{"xml", "<rows><row><id>1</id></row>", "<row><id>é</id></row>", "</rows>"},
		{"ics", "BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:a\nDTSTART:20240229T100000Z\nEND:VEVENT\n", "BEGIN:VEVENT\nUID:b\nDTSTART:20240301\nEND:VEVENT\n", "END:VCALENDAR\n"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			full := []byte(tc.first + tc.next + tc.end)
			for i := 0; i <= len(full); i++ {
				l, n, r := Records(full[:i], tc.kind, false)
				want := 0
				if i >= len(tc.first) {
					want++
				}
				if i >= len(tc.first)+len(tc.next) {
					want++
				}
				if n != want || want > 0 && l != "rows" {
					t.Errorf("cut at %d: %s %d (%s)", i, l, n, r)
				}
			}
		})
	}
}
