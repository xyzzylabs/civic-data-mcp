package strictinput

import (
	"slices"
	"testing"
)

func TestStrictJSON(t *testing.T) {
	decode := func(raw string) ([]string, bool) {
		d, ok := NewJSON([]byte(raw))
		if !ok {
			return nil, false
		}
		var values []string
		ok = d.Object(Fields{"rows": d.Array(2, func() bool {
			var v string
			if !d.Object(Fields{"v": d.Text(&v)}) {
				return false
			}
			values = append(values, v)
			return true
		})})
		return values, ok
	}
	got, ok := decode(`{"rows":[{"v":"\ud83d\ude00"},{"\u0076":"\\ud800"}]}`)
	if !ok || !slices.Equal(got, []string{"😀", `\ud800`}) {
		t.Fatalf("unexpected decode %q", got)
	}
	for _, bad := range []string{
		"", "\xff", "null", "[]", "{}", `{"rows":[]}{}`, `{"rows":[],"rows":[]}`,
		`{"rows":null}`, `{"Rows":[]}`, `{"rows":[],"extra":""}`, `{"rows":[null]}`,
		`{"rows":[{"v":null}]}`, `{"rows":[{"v":"\ud800"}]}`, `{"rows":[{"v":"\udc00\ud800"}]}`,
		`{"rows":[{"v":"a","\u0076":"b"}]}`, `{"rows":[{"v":"a"},{"v":"b"},{"v":"c"}]}`,
	} {
		if _, ok := decode(bad); ok {
			t.Fatalf("accepted malformed JSON object %q", bad)
		}
	}
}

func TestCSVRecords(t *testing.T) {
	const text = "a,b\r\n\"α\r\n\r\nβ\",1\n\n"
	r, ok := NewCSV(text)
	if !ok {
		t.Fatal("valid CSV prefix rejected")
	}
	if h, ok := r.Read(); !ok || !slices.Equal(h, []string{"a", "b"}) || r.Offset() != 5 {
		t.Fatal("bad header or offset")
	}
	if v, ok := r.Read(); !ok || !slices.Equal(v, []string{"α\n\nβ", "1"}) || text[r.Offset():] != "\n" {
		t.Fatal("bad multiline record or offset")
	}
	if !r.More() {
		t.Fatal("blank record discarded")
	}
	if _, ok := r.Read(); ok {
		t.Fatal("blank record accepted")
	}
	for _, bad := range []string{"a,b\r", "a,\xff"} {
		if _, ok := NewCSV(bad); ok {
			t.Fatal("invalid source accepted")
		}
	}
}
