package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"

	"github.com/xyzzylabs/civic-data-mcp/internal/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

const usage = `Usage:
  civic version
  civic schemas
  civic -store DIR import -manifest FILE -archive ZIP -month YYYY-MM
  civic -store DIR get_coverage < question.json
  civic -store DIR get_evidence < lookup.json

Only import writes to the store. Run civic schemas for JSON arguments.`

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help") {
		fmt.Println(usage)
		return
	}
	v, err := run(os.Args[1:], os.Stdin)
	if err != nil {
		var e *snapshot.Error
		if !errors.As(err, &e) {
			e = &snapshot.Error{Code: "invalid_request", Message: err.Error()}
		}
		_ = json.NewEncoder(os.Stderr).Encode(e)
		os.Exit(1)
	}
	if err = json.NewEncoder(os.Stdout).Encode(v); err != nil {
		os.Exit(1)
	}
}

func run(args []string, in io.Reader) (any, error) {
	f := flag.NewFlagSet("civic", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	store := f.String("store", "", "private local store")
	if err := f.Parse(args); err != nil {
		return nil, err
	}
	if f.NArg() == 1 {
		switch f.Arg(0) {
		case "version":
			return map[string]string{"version": service.Version, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH}, nil
		case "schemas":
			return service.Tools, nil
		}
	}
	if *store == "" || f.NArg() == 0 {
		return nil, errors.New("usage: civic [-store DIR] version|schemas|import|get_coverage|get_evidence")
	}
	if f.Arg(0) == "import" {
		flags := flag.NewFlagSet("import", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		manifest := flags.String("manifest", "", "pin manifest")
		archive := flags.String("archive", "", "input ZIP")
		month := flags.String("month", "", "YYYY-MM")
		if err := flags.Parse(f.Args()[1:]); err != nil {
			return nil, err
		}
		if flags.NArg() != 0 || *archive == "" || *manifest == "" || *month == "" {
			return nil, errors.New("usage: civic -store DIR import -manifest FILE -archive ZIP -month YYYY-MM")
		}
		return snapshot.Import(*store, *manifest, *archive, *month, noise.Profile)
	}
	for _, t := range service.Tools {
		if f.NArg() == 1 && f.Arg(0) == t.Name {
			b, err := io.ReadAll(io.LimitReader(in, service.MaxRequest+1))
			if err != nil {
				return nil, fmt.Errorf("read arguments: %w", err)
			}
			return t.Run(*store, b)
		}
	}
	return nil, errors.New("unknown command or extra arguments")
}
