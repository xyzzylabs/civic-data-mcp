// Command source-changes reads one offline digest comparison from stdin.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
)

const maxInput = 256 << 10

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) != 0 {
		return invalid
	}
	raw, err := io.ReadAll(io.LimitReader(in, maxInput+1))
	if err != nil || len(raw) > maxInput || !jsoncheck.UniqueJSON(raw) {
		return invalid
	}

	// Maps preserve exact key spelling. A struct decoder would also accept "ID".
	var fields map[string]json.RawMessage
	var schema, id, coverage string
	var before, after digests
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 5 ||
		json.Unmarshal(fields["schema"], &schema) != nil || schema != "compare_source/v1" ||
		json.Unmarshal(fields["id"], &id) != nil ||
		json.Unmarshal(fields["coverage"], &coverage) != nil ||
		json.Unmarshal(fields["before"], &before) != nil ||
		json.Unmarshal(fields["after"], &after) != nil {
		return invalid
	}
	result, err := compare(id, coverage, before, after)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

func main() {
	if run(os.Args[1:], os.Stdin, os.Stdout) != nil {
		fmt.Fprintln(os.Stderr, invalid)
		os.Exit(1)
	}
}
