package module

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"regexp"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/version"
)

const (
	MaxManifest = 2 << 20
	MaxResponse = 2 << 20
	MaxTools    = 64
)

var Identifier = regexp.MustCompile("^[a-z][a-z0-9_]{0,62}$")

type Manifest struct {
	Protocol     string        `json:"protocol"`
	Name         string        `json:"name"`
	Version      string        `json:"version"`
	Tools        []Tool        `json:"tools"`
	Capabilities *Capabilities `json:"capabilities,omitempty"`
}

// Main implements a single request per invocation. Output is always a single
// JSON object. The process never accepts an executable or a network switch.
func Main(name string, tools ...Tool) {
	configured(name, nil, func(Runtime) ([]Tool, error) { return tools, nil })
}

func configured(name string, caps *Capabilities, build func(Runtime) ([]Tool, error)) {
	var rt Runtime
	var err error
	if caps != nil {
		rt, err = readRuntime(*caps)
	}
	var tools []Tool
	if err == nil {
		tools, err = build(rt)
	}
	var response []byte
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		response, err = serveWith(ctx, name, tools, os.Args[1:], os.Stdin, caps)
		cancel()
	}
	if err != nil {
		var e *snapshot.Error
		if !errors.As(err, &e) {
			e = &snapshot.Error{Code: "module_error", Message: "provider request failed"}
		}
		_ = json.NewEncoder(os.Stderr).Encode(e)
		os.Exit(1)
	}
	if _, err = os.Stdout.Write(append(response, '\n')); err != nil {
		os.Exit(1)
	}
}

func serve(ctx context.Context, name string, tools []Tool, args []string, in io.Reader) ([]byte, error) {
	return serveWith(ctx, name, tools, args, in, nil)
}

func serveWith(ctx context.Context, name string, tools []Tool, args []string, in io.Reader, caps *Capabilities) ([]byte, error) {
	fs := flag.NewFlagSet("provider", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	store := fs.String("store", "", "local store")
	if fs.Parse(args) != nil || fs.NArg() != 1 || !Identifier.MatchString(name) || len(tools) == 0 || len(tools) > MaxTools {
		return nil, invalidRequest()
	}
	if fs.Arg(0) == "schemas" {
		return encode(Manifest{Protocol: Protocol, Name: name, Version: version.Version, Tools: tools, Capabilities: caps}, MaxManifest)
	}
	if *store == "" {
		return nil, invalidRequest()
	}
	for _, tool := range tools {
		if tool.Name != fs.Arg(0) {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(in, MaxRequest+1))
		if err != nil {
			return nil, invalidRequest()
		}
		v, err := tool.RunContext(ctx, *store, b)
		if err != nil {
			return nil, err
		}
		return encode(v, MaxResponse)
	}
	return nil, &snapshot.Error{Code: "unknown_tool", Message: "operation unavailable in this module"}
}

func encode(value any, limit int) ([]byte, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, &snapshot.Error{Code: "budget_exceeded", Message: "provider output too large"}
	}
	return b, nil
}
