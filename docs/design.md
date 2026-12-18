# Contract and extension points

## Offline computation

1. Only the operator can import a local ZIP. Select one pin by basename,
   check the numeric year and month, validate the publisher path and
   copy into private staging while computing SHA-256. Drop URL credentials,
   query and fragment. Reject a mismatch before opening the ZIP.
2. The Barcelona adapter checks the single member against the expected
   basename, validates the complete CSV through EOF and rejects clock
   disagreement or a row outside the requested month. Preserve the observed
   minimum and maximum. Missing hours inside the month are valid.
3. Publish the raw archive, deterministic hourly index and manifest together
   under the SHA-256 of the compact manifest. It binds the pin, capture date,
   parser, transformation, source counts and index digest. A changed input
   gets a new directory. Each query verifies all three files. The store is
   operator-owned. Hashes detect changes relative to a trusted ID and do
   not authenticate the publisher or protect a compromised host.
4. Use named-zone whole-hour boundaries in `[start,end)`. An elapsed hour
   spans 3,600 seconds. Repeated local hours have different offsets.
   Count all in-window numeric rows, including zero and repeated keys.
   Count each installation once per occupied hour. The ceiling uses only
   IDs that reported in this window. A zero ceiling means no ratio is defined.
5. Exclusions are disjoint, applied in order of outside window, missing ID,
   missing level, invalid level. Blank or `NA` means missing. Non-finite
   values are invalid. Duplicates count additional valid rows with the same
   installation ID and UTC second. They may disagree. No freshness field
   exists in this profile. Clock diagnostics cover the whole input.
6. The result digest is SHA-256 over Go `encoding/json.Marshal` of the
   versioned `Coverage` struct with an empty `evidence_id`. It includes
   the normalized request, snapshot ID, rules, warnings and computed values.
   The opaque locator carries the snapshot, hour offsets and digest.
   A fresh process reconstructs the receipt and compares the full ID.
   There is no mutable receipt database or network fallback.

## Limits and failures

This is a local stdio integration for a trusted client and private store.
The v1 tools take a single object and return one aggregate or receipt.
No client paths, URLs, SQL, mode switches, remote transport or downloads.
Arguments are capped at 4 KiB after MCP framing. The SDK reads the envelope
first. At most two server reads run concurrently. No OS isolation is
implied by the server.

The importer caps pin files at 2 MiB, archives at 128 MiB, decompressed
CSV at 768 MiB, line buffers at 4 KiB, rows at 12 million, installations
at 1,024 and occupied installation-hours at 250,000. Snapshot metadata
is limited to 64 KiB and the index to 32 MiB. Limits fail the operation.
Only the strict monthly UTF-8 dialect in the [profile](barcelona.md)
is supported. No partial aggregate is returned on a failed read.

The CLI exits nonzero and writes a JSON error to stderr. MCP tool failures
set `isError` and return the same JSON as text. Codes include `invalid_request`,
`unsupported_edition`, `ambiguous_edition`, `missing_file`, `digest_mismatch`,
`unsupported_format`, `schema_changed`, `outside_coverage`, `budget_exceeded`
and `evidence_unavailable`. A valid empty window is a successful result.

## Adding a source or language

`internal/snapshot.Adapter` supplies the time zone, a descriptor for validated
publisher metadata and a reader for a verified local file. The current CLI
selects `internal/noise.Profile`. For a second compatible publisher, register
a second profile in the operator CLI and add a synthetic fixture. Factor out
shared mappings only when their semantics agree. Different publication formats,
time rules or measurements need explicit readers. The hourly index cannot
represent an annual municipal table or station location history. Give those
a suitable schema and operation version before exposing them.

Planned discovery should keep language independent of source readers.
For example, start with English, Spanish and Catalan aliases for the same
noise concept. Map them to stable publisher identifiers, preserve original
titles and return candidates when a term is ambiguous. A language addition
should include alias, ambiguity and fallback tests. Keep tool names, error
codes, units and receipt digests independent of translated presentation.
The present server accepts structured requests only and emits English prose.

The next milestone is a second verified source with separate station history,
status clocks and freshness rules. Spatial joins, live access and isolated
exports require their own tests. See [the comparison](../approaches.md).
