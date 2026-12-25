# Civic Data MCP guides

Start with the [project walkthrough](../README.md), [architecture](architecture.md) or [tool reference](tools.md). The [examples](../examples/README.md) and [operator scripts](../scripts/README.md) follow the same grouping.

## Shared engine

| Task | Guides |
|---|---|
| Choose a distribution | [Universal host and providers](modules.md), [provider contract](modules.md#provider-contract) |
| Set up a local store | [Readiness checks](local-readiness.md), [source packs and local tables](packs.md), [extension points](design.md) |
| Find data | [Dataset search](search.md), [query planning](planner.md), [reading imported sources](sources.md) |
| Capture portal data | [Portal queries](portals.md), [combined directory](portal-directory.md), [availability and compatibility](portal-catalog.md) |
| Check coverage | [Sample expansion](expanded-coverage.md), [historical pages](historical-coverage.md), [catalog expansion](catalog-expansion.md) |
| Join and assess | [Captured pages](portal-joins.md), [table analytics](table-analytics.md), [join quality](join-quality.md) |
| Work with larger tables | [Polygon intersections](bulk-joins.md), [Parquet and streaming joins](scaling.md), [two-sided streaming](disk-joins.md) |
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
