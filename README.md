# Civic Data MCP

Check how much of a time window is covered by published measurements.
A Go CLI and a read-only MCP stdio server return the same answer and a
verifiable receipt. Both work offline after import.

The first adapter reads **Barcelona's monthly one-minute noise ZIP**.
An hour counts for a monitor when at least one numeric level was reported.
A monitor with one reading and a monitor with sixty readings each contribute
one occupied hour. This measure cannot establish minute completeness, spatial
coverage or sound intensity.

## Run a two-hour example

Use Go 1.25 or newer and a POSIX shell. These examples use `jq` for JSON.
The first build may download Go modules. Runtime needs no API keys, model,
database, network or C compiler.

```sh
go mod download
go mod verify
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -o ./bin/ ./cmd/...
go test -count=1 ./...
bin/civic version

demo=$(go run ./examples/synthetic)
store="$demo/store"
bin/civic -store "$store" import -manifest "$demo/inputs.json" \
  -archive "$demo/2026_01Gen_XarxaSoroll_EqMonitor_Dades_1Min.zip" \
  -month 2026-01 > "$demo/snapshot.json"

jq '{snapshot_id, start:"2026-01-02T00:00:00+01:00",
     end:"2026-01-02T02:00:00+01:00", timezone:"Europe/Madrid", grain:"hour"}' \
  "$demo/snapshot.json" > "$demo/question.json"
bin/civic -store "$store" get_coverage < "$demo/question.json" > "$demo/answer.json"
jq '{rows, reporting_ids, occupied_hours, occupied_id_hours, possible_id_hours, excluded}' \
  "$demo/answer.json"
jq '{evidence_id}' "$demo/answer.json" | bin/civic -store "$store" get_evidence
```

Expected synthetic result — **4 numeric rows, 2 reporting IDs, 2 occupied
hours, 3 of 4 installation-hours**. The fifth row falls exactly at the exclusive
end. The evidence includes the source digest, clock checks, counting rule,
warnings and result digest. Keep the store to look up that receipt later.

## Connect a client

Launch `bin/civic-data-mcp -store "$store"` from the same shell or configure
your MCP client with absolute paths for the executable and the store.
Give the client the snapshot ID from the import. Supply the contents of
`question.json` as the `get_coverage` arguments. Pass the returned
`{"evidence_id":"…"}` to `get_evidence`. The server exposes just those two
tools. Import is a separate operator action.

```json
{
  "mcpServers": {
    "civic-data": {
      "command": "/absolute/path/to/bin/civic-data-mcp",
      "args": ["-store", "/absolute/path/to/store"]
    }
  }
}
```

Run `go test -count=1 -v ./integration -run TestSyntheticStdio` for a real
Go SDK client that starts two successive server processes, discovers the
tools, checks errors and compares structured responses to the CLI.
See [v1 input and output schemas](schemas/v1.json) or run `bin/civic schemas`.

## Use your own copy

See the [Barcelona import and replay guide](docs/barcelona.md) for the
operator manifest, April commands and optional independent regression test.
The repository contains no municipal data. Keep inputs and stores outside
your checkout. Trust the operator who supplies both the pins and the store.

## Extend coverage

Adapters follow a data source and its format. The same receipt mechanism
can serve municipal, regional or national publishers. Only the Barcelona
noise profile has been tested on real files. See [design and limits](docs/design.md)
and [approaches considered](approaches.md).

## License

[MIT](LICENSE) covers this project's original code and documentation.
Dependencies retain their licenses. Publisher data has separate terms.
Independent project with no publisher endorsement.
