package main

import (
	"bytes"
	"flag"
	"strings"
	"testing"
)

func TestExpandOneFlags(t *testing.T) {
	check := func(args string) (bool, error) {
		t.Helper()
		f := flag.NewFlagSet("expand", flag.ContinueOnError)
		f.String("from", "", "")
		f.String("store", "", "")
		f.String("capture-id", "", "")
		f.Bool("online", false, "")
		f.Int("limit", 500, "")
		if err := f.Parse(strings.Fields(args)); err != nil {
			t.Fatal(err)
		}
		return singlePageMode(f)
	}
	for _, args := range []string{"-capture-id id -store s", "-online -capture-id id -store s", "-capture-id="} {
		if single, err := check(args); !single || err != nil {
			t.Fatal(args, err)
		}
	}
	if single, err := check("-from source -store s -limit 55"); single || err != nil {
		t.Fatal("cohort mode changed", err)
	}
	for _, args := range []string{"-capture-id= -from source -online", "-capture-id id -limit 4", "-capture-id id extra"} {
		if _, err := check(args); err == nil {
			t.Fatal("mixed modes", args)
		}
	}
}

func TestExpandOneInput(t *testing.T) {
	const prefix = `{"columns":["day"],"limit":50`
	if !validPageJSON([]byte(prefix + `,"offset":0,"filters":{"day":"2025-01-01"}}`)) {
		t.Fatal("rejected projected request")
	}
	for _, b := range []string{
		`{}`, `null`, `[]`, prefix + `} {}`, prefix + `,"limit":5}`, prefix + `,"Limit":10}`, prefix + `,"offset":null}`,
		prefix + `,"filters":null}`, prefix + `,"filters":{"day":null}}`, prefix + `,"filters":{"day":10}}`,
		prefix + `,"filters":{"day":"a","day":"b"}}`, prefix + `,"group_by":"month"}`, prefix + `,"resource_id":"other"}`,
		prefix + `,"url":"https://example.org"}`, prefix + `,"dataset_id":"other"}`, prefix + `,"portal":"other"}`,
		prefix + `,"query":"select"}`, prefix + `}` + strings.Repeat(" ", 1<<15),
	} {
		var out bytes.Buffer
		err := expandOne(t.Context(), t.TempDir(), "bad", false, strings.NewReader(b), &out)
		if err == nil || !strings.Contains(err.Error(), "expected one JSON object") || out.Len() != 0 {
			t.Fatalf("invalid input reached replay: %.75s (%v)", b, err)
		}
	}
}
