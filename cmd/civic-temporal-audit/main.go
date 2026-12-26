// Command civic-temporal-audit reads snapshot rows on stdin and writes one
// offline coverage report. The caller supplies the roster and time policy.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/xyzzylabs/civic-data-mcp/internal/temporalaudit"
)

func run(args []string, in io.Reader, out, stderr io.Writer) error {
	var c temporalaudit.Config
	f := flag.NewFlagSet("civic-temporal-audit", flag.ContinueOnError)
	f.SetOutput(stderr)
	roster := f.String("roster", "", "local CSV with one id column")
	f.Int64Var(&c.Start, "start", -1, "inclusive Unix second")
	f.Int64Var(&c.End, "end", -1, "exclusive Unix second")
	f.Int64Var(&c.BinSeconds, "bin-seconds", 0, "bin length in seconds")
	f.Int64Var(&c.MaxAge, "max-age-seconds", -1, "inclusive maximum age in seconds")
	f.Usage = func() {
		fmt.Fprintln(stderr, "All flags required. Read id,snapshot_unix,device_unix,in_service CSV from stdin.")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *roster == "" {
		return errors.New("supply -roster and read snapshot rows from stdin")
	}
	file, err := os.Open(*roster)
	if err != nil {
		return err
	}
	defer file.Close()
	report, err := temporalaudit.Audit(c, file, in)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
