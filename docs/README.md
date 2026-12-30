# Civic Data MCP guides

[Install the CLI and server](../README.md#install) · [Connect an MCP client](clients.md) · [Tool reference](tools.md) · [Architecture](architecture.md)

[0.57.0 review and rollback](release-0.57.0.md)

## Choose a starting point

| I want to… | First step | Check the result |
| --- | --- | --- |
| Test a client without downloading city data | [Generate a client entry](../README.md#connect-a-client) | [Check the connection with `doctor`](clients.md#try-the-full-server) |
| Use my own CSV or Parquet | [Build the standalone host](modules.md#build-a-host-with-no-regional-code) | [Import, read and sum a tiny CSV](modules.md#import-and-verify-a-local-table) |
| Verify a listing or an annual series | [Build a local resource index](resources.md) | [Read the evidence for each value](resources.md#read-an-answer) |
| Enable just one city | [Load the Vic pack](clients.md#select-one-city) | [Inspect local releases](catalonia.md#select-and-install) |
| Ask a question about an address | [Prepare the Barcelona inputs](packs.md#from-place-to-hourly-observations) | [Understand a join](joins.md) |
| Compare Barcelona across years | [Check real aerial coverage](orthophotos.md) | [Read building footprints and construction dates](cadastre.md) |
| Collect visual sources | [Search for missing materials](source-packages.md) and [find alternatives](source-packages.md#find-alternatives) | [Build and verify a local ZIP](source-packages.md#build-and-verify) |
| Verify an archive package for research | [Export the original manifest and receipt](research-handoff.md) | [Read the wire contract](research-handoff.md#wire-contract) |
| Use a photograph supplied by an archive | [Record direct archive permissions](archive-permissions.md) | [Check the planned use before packaging](source-packages.md#build-and-verify) |
| Document an event | [Review historical sources](events.md) | [Inspect image rights and credits](archive-images.md) |
| Find a reference-only archive | [Discover ICRC and check its terms](archives.md#reference-only-sources) | [Separate links from timeline hits](events.md#reference-only-context) |
| Explore cultural collections | [Find a repository and save metadata](archives.md) | [Search archive records and open data together](explore.md#search-data-and-archives-together) |
| Search historical newspapers | [Browse Catalan issues](catalan-press.md) · [Import text or scans](newspapers.md) | [Verify a passage](newspapers.md#check-a-result) |
| Follow an organization or place across years | [Search newspapers, archives and open data](timeline.md) | [Read the evidence behind a link](timeline.md#check-a-link) |
| Trace a former name | [Search historical descriptions](historical-search.md) | [Verify a link to a modern record](historical-search.md#check-a-link) |
| Check UTC and local timestamps | [Replay both clock changes](clock-audit.md) | [Read pair, delay and gap diagnostics](clock-audit.md#read-civic-clock-auditv1) |
| Check snapshot coverage by age | [Supply a roster and two clocks](temporal-audit.md) | [Distinguish absent, stale, uncertain and recent IDs](temporal-audit.md#read-the-counts) |
| Verify both audit reports offline | [Run the two synthetic cases](../examples/audit-consumer/README.md) | [Verify saved reports by digest](../examples/audit-consumer/README.md#read-previously-saved-reports) |
| Check the structure of a source | [Screen the catalog](source-structures.md) | [Inspect a sample and its time intervals](inspect-sample.md) |
| Compare large tables | [Check for overlap](table-analytics.md#check-before-joining) | [Check cardinality and totals](disk-joins.md) |
| Upgrade an existing server | [Upgrade from 0.56.0](modules.md#upgrade-from-0560) | [Pin the new installation](modules.md#pin-an-installation) |

Unless a guide specifies the universal host, `bin/civic` and `bin/civic-data-mcp` refer to the **full distribution**. Use the same binary directory and private store throughout a walkthrough. For a versioned installation, replace `bin/` with the directory you built. See [build instructions](clients.md#build-and-test-the-project), [example files](../examples/README.md) and [operator scripts](../scripts/README.md).

## Shared engine

| Task | Guides |
|---|---|
| Choose a distribution | [Universal host and providers](modules.md), [provider contract](modules.md#provider-contract) |
| Set up a local store | [Readiness checks](local-readiness.md), [source packs and local tables](packs.md), [extension points](design.md) |
| Choose a source | [Start with a question](find-source.md), [fetch missing samples and check the choice again](acquire-source.md), [search and preview datasets](explore.md), [compare coverage, quality and provenance](source-selection.md) |
| Discover APIs | [Import and compare publisher metadata](sourcedir.md) |
| Review equivalence | [Semantic catalog](semantics.md), [field meanings and units](field-semantics.md), [publisher methods](method-extraction.md), [value checks](sample-comparison.md) |
| Compare measures | [Indicator definitions, matching and territories](indicators.md), [candidate factors](factors.md) |
| Analyze access | [Transit routes, isochrones and destinations](transportnet.md) |
| Interpret results | [Statistics, trends and gaps](analytics.md), [maps and charts](mcp-apps.md), [export rows](workflows.md#export-rows-locally) |
| Find data | [Dataset search](search.md), [query planning](planner.md), [review and execute a plan](workflows.md), [reading imported sources](sources.md) |
| Capture portal data | [Portal queries](portals.md), [combined directory](portal-directory.md), [availability and compatibility](portal-catalog.md), [map services and GeoPackage checks](barcelona-availability.md) |
| Check coverage | [Sample expansion](expanded-coverage.md), [historical pages](historical-coverage.md), [catalog expansion](catalog-expansion.md) |
| Join and assess | [Captured pages](portal-joins.md), [table analytics](table-analytics.md), [join quality](join-quality.md) |
| Work with larger tables | [Polygon intersections](bulk-joins.md), [Parquet and streaming joins](scaling.md), [two-sided streaming](disk-joins.md) |
| Track changes | [Source history, value revisions and republished data](source-history.md) |
| Verify results | [Version comparisons and evidence](versions.md), [join replay](replay.md) |

## Regional catalogues

| Scope | Guides |
|---|---|
| Spain and Catalonia | [National sources](national-portals.md), [municipal packs](catalonia.md), [Idescat](idescat.md), [field review](coverage-review.md), [NASA POWER](power.md) |
| FGC and Renfe | [GTFS-RT](gtfs-rt.md), [schedules and history](gtfs-rail.md), [route and station context](gtfs-context.md) |
| Barcelona observations | [Noise](barcelona.md), [Bicing](bicing.md), [port weather](port-weather.md) |
| Barcelona queries | [Places and maps](places.md), [radius searches](spatial.md), [time and place joins](joins.md), [period comparisons](comparison.md) |
| Barcelona mobility | [April 2024 inputs](mobility.md), [MITMS district flows](mitms-flows.md), [road states and travel times](barcelona-traffic.md), [gauges](barcelona-gauges.md) |

## Research Edition

Start with the [Barcelona panel](research.md) and its [2024–2025 coverage audit](research-coverage.md).

- [P1](research-p1.md) covers [districts](research-districts.md), [Bicing gaps](research-bicing.md) and [observed weather](research-weather.md).
- [P2](research-p2.md) covers [frozen partitions](research-partitions.md), [isolated windows](research-window.md), [client rehearsal](research-client.md) and [reconciliation](research-reconcile.md).
