// Command resource-inventory projects caller-supplied catalogue metadata offline.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
)

const maxInput = 1 << 20

func convert(in io.Reader) (result, bool) {
	raw, err := io.ReadAll(io.LimitReader(in, maxInput+1))
	if err != nil || len(raw) > maxInput {
		return result{}, false
	}
	q, ok := parse(raw)
	if !ok {
		return result{}, false
	}
	return project(q)
}

func run(args []string, in io.Reader, out, stderr io.Writer) int {
	if len(args) == 0 {
		v, ok := convert(in)
		if ok && json.NewEncoder(out).Encode(v) == nil {
			return 0
		}
	}
	fmt.Fprintln(stderr, "invalid resource inventory")
	return 1
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
