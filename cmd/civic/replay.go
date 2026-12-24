package main

import (
	"errors"
	"io"

	"github.com/xyzzylabs/civic-data-mcp/internal/replay"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
)

// Paths, archive pins and file creation stay outside the MCP surface.
func replayCommand(store, measurements, pack string, online bool, args []string, in io.Reader) (any, error) {
	if online || pack != "" {
		return nil, errors.New("replay uses the offline built-in registry")
	}
	if len(args) == 5 && args[0] == "export_replay" && args[1] == "-tool" && args[3] == "-out" {
		if measurements != "" && args[2] != "join_gtfs_context" {
			return nil, errors.New("-context-store is only for join_gtfs_context")
		}
		b, err := io.ReadAll(io.LimitReader(in, service.MaxRequest+1))
		if err != nil {
			return nil, err
		}
		return replay.Export(store, measurements, args[2], b, args[4])
	}
	if len(args) == 5 && args[0] == "import_replay" && args[1] == "-archive" && args[3] == "-sha256" && measurements == "" {
		return replay.Restore(store, args[2], args[4])
	}
	return nil, errors.New("expected export_replay -tool NAME -out NEW.zip or import_replay -archive FILE.zip -sha256 HEX")
}
