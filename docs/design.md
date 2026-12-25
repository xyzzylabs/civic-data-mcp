# Contract and extension points

See the [package map](architecture.md) for the separation between shared infrastructure, adapters and research workflows.

## Offline computation

1. Only the operator can import a local ZIP, 7z, CSV, JSON, HTML or iCalendar capture.
   Select one pin by basename, check the declared period where applicable,
   validate the publisher path and
   copy into private staging while computing SHA-256. Native profiles require a registered public URL.
   XEMA accepts only the prescribed public queries for the requested period. [NASA POWER](power.md) verifies the point, UTC dates and requested variables. Reject a mismatch before opening the archive.
2. The Barcelona noise adapter checks the single member against the expected
   basename, validates the complete CSV through EOF and rejects clock
   disagreement or a row outside the requested month. Preserve the observed
   minimum and maximum. Missing hours inside the month are valid.
   Bicing adapters count unkeyed and outside-month rows separately and keep
   independent status and location timelines. See [Bicing](bicing.md).
3. Store the raw archive, deterministic index and manifest together
   under the SHA-256 of the compact manifest. It binds the pin, capture date,
   parser, transformation, source counts and index digest. A changed input
   gets a new directory. Analytical queries verify all three files. Discovery
   checks the manifest and backing file presence. The store is
   operator-owned. Hashes detect changes relative to a trusted ID and do
   not authenticate the publisher or protect a compromised host.
4. Use named-zone whole-hour boundaries in `[start,end)`. An elapsed hour
   spans 3,600 seconds. Repeated local hours have different offsets.
   For noise, count all in-window numeric rows, including zero and repeated keys.
   Count each installation once per occupied hour. The ceiling uses only
   IDs that reported in this window. A zero ceiling means no ratio is defined.
5. Noise exclusions are disjoint, applied in order of outside window, missing ID,
   missing level, invalid level. Blank or `NA` means missing. Non-finite
   values are invalid. Duplicates count additional valid rows with the same
   installation ID and UTC second. They may disagree. No freshness field
   exists in this profile. Clock diagnostics cover the whole input.
6. The result digest is SHA-256 over Go `encoding/json.Marshal` of the
   versioned `Coverage`, `WeatherCoverage`, `History`, `Spatial`, `Comparison`,
   `Description`, `DataPage` or `join_sources` result struct with an empty `evidence_id`. It includes
   the normalized request, snapshot ID, rules, warnings and computed values.
   The opaque locator carries the snapshot, hour offsets and digest for coverage.
   A location receipt binds its normalized query and both snapshot IDs
   when a status snapshot is supplied. Its locator embeds the query as
   URL-safe base64. Spatial receipts also bind the page and all selected sources.
   [Comparison receipts](comparison.md) bind both windows, weather filters,
   monitor ID, location policy, metrics and matching rules to one source set.
   Table receipts bind filters, selected fields, group and cursor. A description
   binds the source, capabilities and optional field inventory.
   [Join receipts](joins.md) include all observation and geometry snapshot IDs,
   the area, window, page, source order, filters and clock choices. Each source
   is verified again during replay.
   The locators are readable and must stay with their source data.
   A fresh process reconstructs the receipt and compares the full ID.
   There is no mutable receipt database or network fallback.

## Limits and failures

This is a local stdio integration for a trusted client and private store.
The v1 tools take a single object and return an aggregate, receipt or bounded page.
Clients cannot choose a path, URL, pack, SQL statement or network mode.
The default registry is read-only. With [operator-enabled acquisition](packs.md)
the server can send public search terms to the Barcelona portal and install
a selected source from the active pack. All analysis and replay remain local.
Arguments are capped at 4 KiB after MCP framing. The SDK reads the envelope
first. At most two server calls run concurrently. No OS isolation is
implied by the server.

The importer caps pin files at 2 MiB and archives at 128 MiB. Noise limits decompressed
CSV at 768 MiB, line buffers at 4 KiB, rows at 12 million, installations
at 1,024 and occupied installation-hours at 250,000. Snapshot metadata
is limited to 64 KiB and the index to 96 MiB. Discovery checks at most 4,096 store entries.
[Noise](barcelona.md) and [Bicing](bicing.md) have distinct monthly UTF-8
profiles. Limits fail the operation. No partial aggregate is returned on a failed read.

The CLI exits nonzero and writes a JSON error to stderr. MCP tool failures
set `isError` and return the same JSON as text. Codes include `invalid_request`,
`unsupported_edition`, `ambiguous_edition`, `missing_file`, `digest_mismatch`,
`unsupported_format`, `schema_changed`, `outside_coverage`, `budget_exceeded`
and `evidence_unavailable`. A valid empty window is a successful result.

## Adding a source or language

For a flat CSV or JSON dataset, start with a [source pack](packs.md).
For custom formats, `internal/core/snapshot.Adapter` supplies the time zone, a descriptor for validated
publisher metadata and a reader for a verified local file. The CLI checks [registered table editions](sources.md)
before routing other inputs to the noise, equipment, Bicing and weather readers.
`WholeFile` handles annual, reference and mixed-period editions. The matching
reader validates origin, bytes, structure and fields. Add a table profile
and test for a new native format. New measurements and joins also need
explicit unit, quality, clock and eligibility rules. See [spatial queries](spatial.md).

Search aliases are separate from parser rules. See [language coverage](search.md).
Keep tool names, error codes, units and receipt digests independent of translated
presentation. The server emits English descriptions.

The [port profile](port-weather.md) stores numeric ten-minute availability
separately from quality flags. The [April XEMA check](spatial.md#april-xema-check) compares published
half-hours with the joint result. Missing quality flags and non-accepted
flags are tracked separately from invalid numeric readings in XEMA parser v2.
Live access and isolated exports remain separate. See [the comparison](../approaches.md).

## Live portal boundary

[Public portal access](portals.md) uses provider-specific endpoint constructors and a separate allowlist. It shares the public-IP dialer with acquisition, permits only the [checked static file aliases](portal-catalog.md#publisher-specific-behaviour) and does not change the URLs eligible for reviewed imports. `capture_portal` writes an immutable page under `portal-pages/`. `replay_portal` verifies the envelope ID, request sequence, input digests and reconstructed result without issuing HTTP calls. [Portal joins](portal-joins.md) read those verified pages through the same replay function. They use a separate namespace from reviewed snapshots and preserve row multiplicity. A portal query cannot issue a `snapshot_id` or enter `join_sources`.

`internal/portaljoin` combines compatible pages before profiling the captured projection. A profile counts usable, missing, invalid and unresolved values. A join applies all requested predicates, tracks the first exclusion per input row and paginates only after counting the full set of matches. [File imports](bulk-joins.md) share the portal decoders and live in `portal-tables/`. An operator-supplied pin binds the file digest, projection, citation and access date. Only the CLI can import or export files. The engine groups right-hand rows by time, municipality and exact keys. Equality joins count whole groups and select ordinal ranges without enumerating every pair. Spatial joins build a packed R-tree per matching group, sort candidate offsets and evaluate the exact relation or radius. Prepared polygon indices live only for the duration of a request. The digest covers the Go JSON encoding of the result with `result_sha256` omitted. Recompute it by replaying the saved request with the same version.

[Catalogue scans](portal-catalog.md) bind metadata extracts to frozen bulk receipts. The operator rebuild verifies each successful capture, checks the origin of each unsuccessful probe and writes a digest-addressed index under `portal-catalogs/`. The index contains field profiles and source references without sampled row values. A search checks the index digest. Suggested joins verify the corresponding captures again. An observed network failure is a journal entry, not proof that the dataset is permanently inaccessible.
