# Connecting MCP clients

Both server builds use stdio by default. The enabled tools, resources, prompts and interactive views follow the selected profile or module configuration on either transport.

## Local Streamable HTTP

For a client that supports a custom authorization header, start a separate server process with an existing private store.

```sh
export CIVIC_MCP_TOKEN="$(openssl rand -hex 32)"
bin/civic-data-mcp -store "$store" -http 127.0.0.1:8765
```

Set the endpoint to `http://127.0.0.1:8765/mcp`. Configure the client to send `Authorization: Bearer <token>` using the same secret through its private configuration. Keep the token out of command arguments, URLs, source files and logs. A token grants access to every enabled tool and the data those tools can read. Use a dedicated store and a limited profile where practical. Rotate the token by restarting the server with a fresh value.

- The listener accepts only the literal IPv4 address `127.0.0.1` with a port from 1 to 65535. The host header must match the configured address and port. When present, Origin must match the exact HTTP origin. Cross-origin browser clients are unsupported.
- The token must contain 32–128 ASCII letters, digits, hyphens or underscores. Use a cryptographically random value. The server rejects the combination of `-http` and `-online`.
- Use the stateless Streamable HTTP POST transport with JSON responses. Disable standalone SSE where configurable. GET and DELETE return 405. There are no resumable sessions, server-initiated requests, TLS termination or OAuth discovery. Keep the listener private and avoid forwarding it.
- Each POST accepts one JSON-RPC object. Limits apply to each request body (64 KiB), tool arguments (4 KiB), simultaneous HTTP requests (8) and simultaneous tool calls (2). Excess HTTP requests return 429. Excess tool calls return a structured `budget_exceeded` error.

## Resources and prompts

These resources describe the running server. Reading them does not run queries or enumerate files.

| URI | Contents |
| --- | --- |
| `civic://server/tools` | JSON version, active tool names and schema template |
| `civic://server/tool/{name}` | JSON contract for a single enabled tool, including its input and output schemas |
| `civic://server/guide` | Markdown guide to available workflows and interpreting results |
| `ui://civic-data/visualizer-v1.html` | Self-contained HTML view, available when a supported tool is enabled |

The `explore_tools` prompt asks the client to summarize available workflows. When `doctor` is enabled, `inspect_store` asks the client to report availability and gaps. Fetching a prompt returns a user message. The client decides whether to act on it.

Three prompts accept a single nonempty `question`. Each appears only when its tool is enabled.

- `choose_source` accepts up to 240 characters. It asks the client to run [`find_source`](find-source.md) and explain the choice or the reason a source could not be selected.
- `compare_annual_counts` accepts up to 240 characters. It guides the client through [resource discovery, annual counts and evidence](resources.md) without any downloads.
- `plan_local` accepts up to 160 characters. It asks the client to use [`plan_query`](planner.md) to prepare a plan without executing it.

## Interactive results

Hosts supporting MCP Apps can follow `_meta.ui.resourceUri` to a `text/html;profile=mcp-app` resource and render it in a sandbox. The same calls always return JSON in text and structured content. The embedded view works from the current result page and never calls tools, requests tiles, loads third-party scripts or fetches subsequent pages.

- **Maps** for `get_geojson`, [`transit_isochrone` and `analyze_accessibility`](transportnet.md) support drag, zoom, fit and feature inspection. Points, lines, polygons and multipolygons use a local north-up projection of WGS84 coordinates. Walking catchments show straight-line reach from a station and ignore physical barriers. The scale is approximate. Use the source geometry for measurements. The view handles up to 100 features and 150,000 coordinate pairs.
- **Charts** for `aggregate_table`, `analyze_table`, `pivot_table`, `compare_groups` and `analyze_series` support measure and row selection. Series switch between lines and bars. A cross indicates a missing value. A zero appears on the baseline. The view shows up to 20 rows per result. Use the JSON response for exact decimal strings, full labels, exclusions and pagination.
- **Query results** from `answer_query` and `execute_plan` show returned feature collections on the map. Other results use answer text or a compact preview. Check the full response for warnings and evidence.

## Verification

```sh
go test ./internal/stdio
CIVIC_HTTP_TEST=1 go test -count=1 -run '^TestStreamableHTTP$' ./internal/stdio
node internal/stdio/testdata/view.cjs
```

The first command exercises the Go SDK without opening a socket. The second runs the SDK client over a temporary loopback listener. The optional browser test needs an existing Playwright module and Chromium. Set `CHROMIUM` to a local executable if needed. The test simulates an MCP Apps host with network requests blocked. Additional arguments can point to nonempty JSON result pages for maps or charts.

Protocol references accessed 2026-12-25 include [MCP transports](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports) and [MCP Apps](https://github.com/modelcontextprotocol/ext-apps/blob/main/specification/2026-01-26/apps.mdx).
