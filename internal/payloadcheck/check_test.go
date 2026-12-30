package payloadcheck

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"
	"testing"
)

func refused(t *testing.T, r Report, code string) {
	t.Helper()
	if r.Valid || r.Level != "rejected" || r.Rows != 0 || r.Files != 0 || len(r.Reasons) != 1 || r.Reasons[0] != code {
		t.Fatalf("want rejection %s, got %+v", code, r)
	}
}

func TestPrefixesNeverVerify(t *testing.T) {
	for kind, raw := range map[string]string{
		"csv": "\xef\xbb\xbf  a,b\n1,\xe2", "pdf": "%PDF-1.6", "zip": "PK\x03\x04", "station": "01234567890202501ABCD",
	} {
		for _, test := range []struct{ data, reason string }{{raw, "prefix_only"}, {raw[:1], "insufficient_prefix"}, {"", "insufficient_prefix"}} {
			r := Check([]byte(test.data), kind, false, nil)
			if r.Valid || r.Level != "prefix" || len(r.Reasons) != 1 || r.Reasons[0] != test.reason {
				t.Fatalf("%s, expected %s, got %+v", kind, test.reason, r)
			}
		}
	}
	refused(t, Check([]byte("%PDF-1,2"), "csv", false, nil), "format_mismatch")
	refused(t, Check([]byte("id\n1,2"), "csv", false, nil), "format_mismatch")
	refused(t, Check([]byte("a,b\x00"), "csv", false, nil), "binary_text")
	refused(t, Check([]byte("other"), "zip", false, nil), "format_mismatch")
	refused(t, Check(make([]byte, MaxPrefix+1), "pdf", false, nil), "size_limit")
	refused(t, Check(make([]byte, MaxBytes+1), "pdf", true, nil), "size_limit")
	refused(t, Check(nil, "csv", true, nil), "empty_payload")
	refused(t, Check(nil, "xml", false, nil), "unsupported_kind")
	refused(t, Check(nil, "pdf", false, []string{"id"}), "invalid_required_fields")
}

func TestMasquerades(t *testing.T) {
	for raw, code := range map[string]string{
		" \n<html>error,please retry</html>":  "markup_instead_of_data",
		"\xef\xbb\xbf \t{\"key\":\"hidden\"}": "json_instead_of_data",
		"[1,2]":                               "json_instead_of_data",
		"Error, please retry":                 "error_response",
		"HTTP/1.1 503 Service Unavailable":    "error_response",
	} {
		for _, kind := range []string{"csv", "zip", "pdf", "station"} {
			for _, complete := range []bool{false, true} {
				refused(t, Check([]byte(raw), kind, complete, nil), code)
			}
		}
	}
}

func TestCSV(t *testing.T) {
	for _, raw := range []string{
		"\xef\xbb\xbfid,nom\r\n1,\"a,\r\n\r\nb\"\r\n2,\"\"\"x\"\"\"",
		"id;nom\n1;naïve\n2;á\n", "id\tnom\n1\tone\n2\ttwo\n",
	} {
		r := Check([]byte(raw), "csv", true, []string{"nom", "id"})
		if !r.Valid || r.Level != "records" || r.Rows != 2 || r.Reasons == nil || len(r.Reasons) != 0 {
			t.Fatalf("unexpected CSV report %+v", r)
		}
	}
	for raw, code := range map[string]string{
		"id,name\n":                     "no_data_rows",
		"id,id\n1,two\n":                "invalid_header",
		"id,\n1,2":                      "invalid_header",
		"id,other\n1,2":                 "missing_columns",
		"id;name,value\n1;2,3":          "ambiguous_delimiter",
		"field\n1,2":                    "missing_delimiter",
		"id,name\n1,ok\n2":              "invalid_csv_record",
		"id,name\n1,ok\n2,\"unfinished": "invalid_csv_record",
		"id,name\r\n\r\n1,two":          "blank_record",
		"id,name\n1,ok\n\n":             "blank_record",
		"id,name\n1,\xff":               "invalid_utf8",
		"id,name\n" + strings.Repeat(",", MaxFields):     "column_limit",
		"id,name\n" + strings.Repeat("1,2\n", MaxRows+1): "row_limit",
	} {
		refused(t, Check([]byte(raw), "csv", true, []string{"name"}), code)
	}
	for _, fields := range [][]string{{"", "field"}, {"field", "field"}, {"\x00"}, {strings.Repeat("x", 257)}, make([]string, MaxFields+1)} {
		refused(t, Check([]byte("id,v\n1,2"), "csv", true, fields), "invalid_required_fields")
	}
	r := Check([]byte("id,name\n1,hidden"), "csv", true, []string{"missing"})
	wire, err := json.Marshal(r)
	if err != nil || string(wire) != "{\"valid\":false,\"level\":\"rejected\",\"reasons\":[\"missing_columns\"],\"rows\":0,\"files\":0}" {
		t.Fatalf("unexpected output %s", wire)
	}
}

func TestStation(t *testing.T) {
	const row = "A1B2C3D4E5F202412ABCD"
	r := Check([]byte(row+"    0\r\n"+row), "station", true, nil)
	if !r.Valid || r.Level != "records" || r.Rows != 2 {
		t.Fatalf("unexpected station report %+v", r)
	}
	for _, bad := range []string{"", row[:20], row + "é", row + "\t", row + "\rX", strings.Replace(row, "12ABCD", "13ABCD", 1)} {
		refused(t, Check([]byte(row+"\n"+bad+"\n"), "station", true, nil), "invalid_station_record")
	}
}

func TestPDFStructure(t *testing.T) {
	const doc = "%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n"
	const classic = "xref\n0 2\n0000000000 65535 f \n0000000009 00000 n \ntrailer\n<< /Root 1 0 R /Size 2 >>\n"
	const stream = "2 0 obj\n<< /Type /XRef >>\nstream\nx\nendstream\nendobj\n"
	for _, ref := range []string{classic, stream} {
		raw := fmt.Sprintf("%s%sstartxref\n%d\n%%%%EOF\n", doc, ref, len(doc))
		r := Check([]byte(raw), "pdf", true, nil)
		if !r.Valid || r.Level != "structure" || r.Rows != 0 || r.Files != 0 {
			t.Fatalf("unexpected PDF report %+v", r)
		}
	}
	refused(t, Check([]byte("%PDF-"), "pdf", true, nil), "invalid_pdf_header")
	refused(t, Check([]byte(doc), "pdf", true, nil), "missing_pdf_trailer")
	for _, offset := range []string{"0", "999999999999999999999999999", "1"} {
		refused(t, Check([]byte(doc+"startxref\n"+offset+"\n%%EOF\n"), "pdf", true, nil), "invalid_pdf_xref")
	}
}

func archive(t *testing.T, entries ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, name := range entries {
		h := &zip.FileHeader{Name: name, Method: zip.Store}
		if name == "link" {
			h.SetMode(fs.ModeSymlink | 0777)
		}
		if name == "table.csv" {
			h.Method = zip.Deflate
		}
		member, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(name, "/") {
			if _, err := member.Write([]byte("id,name\n1,hidden\n")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestZIP(t *testing.T) {
	valid := archive(t, "archive/", "archive/count.csv", "table.csv")
	r := Check(valid, "zip", true, nil)
	if !r.Valid || r.Level != "structure" || r.Files != 2 || r.Rows != 0 {
		t.Fatalf("unexpected zip report %+v", r)
	}
	refused(t, Check(valid[:len(valid)-1], "zip", true, nil), "invalid_zip_directory")
	damaged := bytes.Replace(valid, []byte("hidden"), []byte("broken"), 1)
	refused(t, Check(damaged, "zip", true, nil), "zip_integrity")
	for _, name := range []string{"../a", "/path", "C:/root", "a\\b", "a//b", "a/../b", "link", "a\nb"} {
		if r := Check(archive(t, name), "zip", true, nil); r.Valid || r.Level != "rejected" {
			t.Fatalf("unexpected zip acceptance %+v", r)
		}
	}
	refused(t, Check(archive(t, "only/"), "zip", true, nil), "empty_zip")
	refused(t, Check(archive(t, "NAME", "name"), "zip", true, nil), "duplicate_zip_member")
	refused(t, Check(archive(t, "a/b", "a"), "zip", true, nil), "conflicting_zip_paths")
	oversized := archive(t, "sample")
	header := bytes.Index(oversized, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(oversized[header+24:], MaxBytes+1)
	refused(t, Check(oversized, "zip", true, nil), "zip_size_limit")
	entries := make([]string, maxEntries+1)
	for i := range entries {
		entries[i] = fmt.Sprintf("a%d", i)
	}
	refused(t, Check(archive(t, entries...), "zip", true, nil), "invalid_zip_directory")
}
