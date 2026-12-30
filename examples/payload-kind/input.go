package main

import (
	"encoding/base64"

	"github.com/xyzzylabs/civic-data-mcp/internal/payloadcheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/strictinput"
)

const maxPrefix = payloadcheck.MaxPrefix

type query struct {
	kind   string
	prefix []byte
}

func parse(raw []byte) (query, bool) {
	d, ok := strictinput.NewJSON(raw)
	if !ok {
		return query{}, false
	}
	var schema, kind, encoded string
	if !d.Object(strictinput.Fields{
		"schema": d.Text(&schema), "kind": d.Text(&kind), "prefix": d.Text(&encoded),
	}) || schema != "payload_kind/v1" {
		return query{}, false
	}

	enc := base64.StdEncoding
	if encoded == "" || len(encoded) > enc.EncodedLen(maxPrefix) {
		return query{}, false
	}
	// Round-trip to exclude line breaks, missing padding and nonzero pad bits.
	prefix, err := enc.DecodeString(encoded)
	if err != nil || len(prefix) == 0 || len(prefix) > maxPrefix || enc.EncodeToString(prefix) != encoded {
		return query{}, false
	}
	return query{kind, prefix}, true
}
