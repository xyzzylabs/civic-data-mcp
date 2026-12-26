// Command civic-clock-audit checks UTC, local and device clocks on stdin.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/xyzzylabs/civic-data-mcp/internal/clockaudit"
)

func run(args []string, in io.Reader, out, stderr io.Writer) error {
	var c clockaudit.Config
	f := flag.NewFlagSet("civic-clock-audit", flag.ContinueOnError)
	f.SetOutput(stderr)
	f.StringVar(&c.Zone, "zone", "", "IANA time zone for snapshot_local")
	f.Int64Var(&c.Cadence, "cadence-seconds", 0, "expected interval between UTC snapshots")
	f.Int64Var(&c.MaxDelay, "max-delay-seconds", -1, "inclusive maximum device delay")
	f.Usage = func() {
		fmt.Fprintln(stderr, "All flags required. Read id,snapshot_utc,snapshot_local,device_utc,value CSV from stdin.")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("read clock pairs from stdin, no positional arguments")
	}
	report, err := clockaudit.Audit(c, in)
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
