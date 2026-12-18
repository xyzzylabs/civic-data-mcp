# Which component can answer the coverage question?

Decision, 2026-12-18. Can a client choose a specific Barcelona month, check the
publisher bytes and observed dates, compute coverage in space and time, show
excluded rows and replay that answer offline?

| Approach | Edition | Bytes + observed period | Spatial / temporal calculation | Exclusions | Offline |
|---|---|---|---|---|---|
| Lab evidence replay 0.1.0 | Missing, frozen tasks | Missing for ZIP | Missing / missing | Missing for measurements | Demonstrated for saved packets only |
| [datos.gob.es tutorial](https://datos.gob.es/es/ejercicios-de-datos/agente-conversacional-con-mcp-server-para-datosgobes) | Documented distribution discovery, missing period selector | Missing | Missing / missing | Missing | Missing, catalogue calls |
| [Opendata.cat](https://github.com/xaviviro/Opendata.cat-MCP-Server) | Demonstrated dataset search, specific edition unknown | Unknown | Unknown / unknown for this archive | Unknown | Missing on documented portal path |
| [mcp-server-duckdb 1.1.0](https://pypi.org/project/mcp-server-duckdb/1.1.0/) | Missing built-in selector | Missing built-in check | Unknown spatial setup / documented general SQL over prepared tables | User SQL required, missing receipt | Documented local database, archive replay unknown |

Missing refers to the inspected interface. Unknown means the evidence does not settle it.
Primary web documentation and local notes inspected 2026-12-18. No new external
server, publisher fetch or model run. Historical demonstrations are separate from
the product tests.

- A private frozen replay (0.1.0, Go SDK 1.6.1) demonstrated local packet
  delivery in July 2026. No license for reuse assumed. The product selects
  an explicit edition before applying any limits.
- [Notebook 0e03c89](https://github.com/Admindatosgobes/Laboratorio-de-Datos/blob/0e03c89eac38b4014babaae6ea0444238b5bf23b/Data%20Science/Agente%20Conversacional%20con%20MCP%20server/notebook.ipynb)
  inspected by the lab 2026-07-11. Five catalogue tools.
  [Tutorial materials](https://github.com/Admindatosgobes/Laboratorio-de-Datos/tree/0e03c89eac38b4014babaae6ea0444238b5bf23b/Data%20Science/Agente%20Conversacional%20con%20MCP%20server)
  list CC BY 4.0. Standalone software rights unresolved.
- Opendata.cat README through 0.6.0 states MIT. An earlier 0.4.0 endpoint
  probe on 2026-06-28 showed discovery. See also the [historical code](https://github.com/xaviviro/Opendata.cat-MCP-Server/tree/c4b569ada99b3577a8f670faa084cd300f025159).
  Current endpoint parity unknown. Keep it as an optional future adapter.
- [DuckDB integration](https://github.com/ktanaka101/mcp-server-duckdb), MIT, documentation only.
  Read-only mode still exposes client SQL. Consider the storage engine after measurement.
  No third-party server code or lab implementation copied.

Use a streaming Go importer, a verified local hourly index and two typed tools.
Reuse the [Go SDK 1.6.1](https://pkg.go.dev/github.com/modelcontextprotocol/go-sdk@v1.6.1/mcp)
for transport. Its [license](https://github.com/modelcontextprotocol/go-sdk/blob/v1.6.1/LICENSE)
describes the MIT to Apache-2.0 transition and CC BY 4.0 documentation.
Check dependency and data rights before any distribution. Spatial queries require
separate installation histories and remain outside this first path.
