package main

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"schema":"payload_kind/v1","kind":"csv","prefix":"aWQsbmFtZQo="}`
const accept = `{"schema":"payload_kind_result/v1","route":"accept"}` + "\n"
const review = `{"schema":"payload_kind_result/v1","route":"review"}` + "\n"

func request(kind, prefix string) string {
	return fmt.Sprintf(`{"schema":"payload_kind/v1","kind":%q,"prefix":%q}`,
		kind, base64.StdEncoding.EncodeToString([]byte(prefix)))
}

func check(t *testing.T, input, want string, args ...string) {
	t.Helper()
	var out, stderr strings.Builder
	code := run(args, strings.NewReader(input), &out, &stderr)
	if want == "" {
		if code != 1 || out.Len() != 0 || stderr.String() != "invalid payload request\n" {
			t.Fatalf("refusal: exit %d, stdout bytes %d, stderr bytes %d", code, out.Len(), stderr.Len())
		}
		return
	}
	if code != 0 || out.String() != want || stderr.Len() != 0 {
		t.Fatalf("unexpected route: exit %d, stdout bytes %d, stderr bytes %d", code, out.Len(), stderr.Len())
	}
}

func TestSignatures(t *testing.T) {
	for _, tc := range []struct{ kind, magic string }{
		{"pdf", "%PDF-"}, {"zip", "PK\x03\x04"},
	} {
		check(t, request(tc.kind, tc.magic), accept)
		check(t, request(tc.kind, tc.magic+"\x00\xff"), accept)
		check(t, request(tc.kind, " "+tc.magic), review)
		for n := 1; n < len(tc.magic); n++ {
			check(t, request(tc.kind, tc.magic[:n]), review)
		}
	}
	check(t, request("pdf", "%pdf-1.0"), review)
	check(t, request("zip", "PK\x05\x06"), review)
	check(t, request("zip", "%PDF-1.0"), review)
}

func TestCSV(t *testing.T) {
	check(t, sample, accept)
	for _, s := range []string{
		"a,b", "a\tb", "a;b\rnext", "\xef\xbb\xbf \t\r\n\n\v\f x,y\n",
		"x,y\nsplit \xe2\x82", "x,\xf0", "\n\r\n  name;value\r\n",
	} {
		check(t, request("csv", s), accept)
	}
	for _, s := range []string{
		"x", " \f\v\r\n\t", "\xef\xbb\xbf", "\x00x,y", "a,b\r\nc\x00d",
		"first\nx,y", "first\rx,y", "\n \r\nfirst\r\nx\ty",
		" \t{\"n\":1,\"v\":2}", "\xef\xbb\xbf \r\n[1,2]", "PK\x03\x04\x00,",
	} {
		check(t, request("csv", s), review)
	}
}

func TestHTMLMasquerade(t *testing.T) {
	const html = "\xef\xbb\xbf \r\n  <html>not,a,table; %PDF-</html>"
	for _, kind := range []string{"csv", "station", "zip", "pdf"} {
		check(t, request(kind, html), review)
	}
}

func TestStation(t *testing.T) {
	const id = "A1B2C3D4E5F"
	const valid = id + "202401X1Y2"
	for month := 1; month <= 12; month++ {
		check(t, request("station", fmt.Sprintf("%s2024%02dX1Y2", id, month)), accept)
	}
	check(t, request("station", "01234567890000012ABCD\r\nnext"), accept)
	check(t, request("station", valid+"more\n\xff"), accept)
	for _, s := range []string{
		valid[:20], " " + valid, "\n" + valid, valid[:19] + "\r\n" + valid[19:],
		"a" + valid[1:], "_" + valid[1:], id + "20X401X1Y2", id + "202400X1Y2",
		id + "202413X1Y2", id + "20241aX1Y2", id + "202401aBCD", id + "202401ABC_",
		valid + "\x00", valid + "\nnext\x00",
	} {
		check(t, request("station", s), review)
	}
}

func TestLimits(t *testing.T) {
	full := sample + strings.Repeat(" ", maxInput-len(sample))
	check(t, full, accept)
	check(t, full+" ", "")
	check(t, request("pdf", "\xff"), review)
	payload := "a,b" + strings.Repeat("x", maxPrefix-3)
	check(t, request("csv", payload), accept)
	// 8192 and 8193 bytes have the same encoded length.
	check(t, request("csv", payload+"x"), "")
	check(t, request("csv", payload+"xx"), "")
}

func TestRefusals(t *testing.T) {
	check(t, sample, "", "unexpected")
	for _, s := range []string{"", "null", "[]", "{}", sample[:len(sample)-1], sample + "{}", sample + "\xff"} {
		check(t, s, "")
	}
	for _, change := range [][2]string{
		{`"schema"`, `"Schema"`},
		{`"payload_kind/v1"`, `"payload_kind/v2"`},
		{`"kind"`, `"other":0,"kind"`},
		{`"prefix"`, `"prefix":"YQ==","pr\u0065fix"`},
		{`"kind":"csv",`, ""},
		{`"csv"`, `"CSV"`},
		{`"csv"`, `"other"`},
		{`"csv"`, `null`},
		{`"aWQsbmFtZQo="`, `null`},
		{`"aWQsbmFtZQo="`, `1`},
		{`"aWQsbmFtZQo="`, `[]`},
		{`"aWQsbmFtZQo="`, `"\ud800"`},
		{"aWQsbmFtZQo=", "\xff"},
	} {
		check(t, strings.Replace(sample, change[0], change[1], 1), "")
	}
	for _, prefix := range []string{
		"", "!", "YQ", "YQ=", "YQ===", "YQ==YQ==", "YR==", "YWJ=", "_w==", "-w==", " YQ==", "Y Q==",
		`YQ==\n`, `Y\r\nQ==`, `YQ==\t`,
	} {
		check(t, strings.Replace(sample, "aWQsbmFtZQo=", prefix, 1), "")
	}
}
