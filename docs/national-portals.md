# Spanish national sources for Catalonia

These [portal queries](portals.md) cover selected INE tables, REData widgets and one MITECO feed. The curated catalogue lists only supported entries. Use `browse_portal` and `describe_portal_dataset` with `-online` to inspect IDs and fields. These two operations read the built-in catalogue. Each query or capture reads one public JSON response, subject to the engine cache and 8 MiB limit.

Pass one request below to `bin/civic -store "$store" -online query_portal` or `capture_portal`. The same arguments work over MCP. Use `next_offset` to continue. Pages contain at most 20 rows. Exact field filters are applied before pagination and projection. The returned `total` counts matching observations or stations within the requested source window.

## INE

[INE table data](https://www.ine.es/dyngs/DAB/index.htm?cid=1102) covers consumer and housing prices, employment, population, households, migration, tourism and industrial production in this selection. The adapter requests `tv=70:9005` and checks every series for autonomous community code `09`. `filters.nult` asks for 1 to 12 recent observations per series, default 4. A `year` filter narrows this window locally.

```json
{"portal":"ine","dataset_id":"24078","filters":{"nult":"4"},"columns":["series_id","date","value","unit","scale_factor","status"]}
```

[Table 24078](https://servicios.ine.es/wstempus/js/ES/DATOS_TABLA/24078?nult=4&det=2&tip=AM&tv=70:9005) is the general consumer price index. Check the original period, unit, scale factor and status before comparing series. Values retain the published scale. A null is missing. In the 2026-12-23 check, the two migration tables each supplied 232 nulls across 244 positions because only three nationalities per period had values.

## Red Eléctrica

[REData](https://www.ree.es/es/datos/apidatos) widgets cover demand (`dem1`), generation by technology (`gen1`), renewable and non-renewable generation (`gen2`), renewable technologies (`gen3`) and the electricity balance (`bal1`). The [regional selector](https://www.ree.es/themes/custom/ree/js/ree.js) sets `geo_limit=ccaa` and `geo_ids=9` for Catalonia. The widget response omits the region, so the query URL provides the geographical scope. `filters.year` requests one calendar year from 2015 through the current year, default 2025. Actual availability varies.

```json
{"portal":"ree","dataset_id":"dem1","filters":{"year":"2025","date":"2025-04-01"}}
```

The [2025 demand response](https://apidatos.ree.es/es/datos/demanda/evolucion?start_date=2025-01-01T00:00&end_date=2025-12-31T23:59&time_trunc=month&geo_trunc=electric_system&geo_limit=ccaa&geo_ids=9) contained 12 monthly values. The solar thermal series in `gen1` contained 8. Dates follow the source offset. Missing months stay absent. The adapter preserves `value` and `percentage` without conversion. Some responses omit units. Check the widget before interpreting a value. Totals and component series overlap across widgets. INE and REData queries each accept up to 800 series and 9,600 observations.

## MITECO

The [ministry API](https://energia.serviciosmin.gob.es/ServiciosRestCarburantes/PreciosCarburantes/help) publishes current [station prices for Catalonia](https://energia.serviciosmin.gob.es/ServiciosRestCarburantes/PreciosCarburantes/EstacionesTerrestres/FiltroCCAA/09). The adapter reads up to 5,000 stations. `timestamp` describes the feed, with no supplied time zone. The 23 price fields preserve source units. Blank prices become null. The ministry's `miteco_municipality_id` uses a different code system from INE municipality codes.

```json
{"portal":"miteco","dataset_id":"estaciones-terrestres","filters":{"municipality":"Barcelona"},"columns":["station_id","brand","address","latitude","longitude","gasoline_95_e5","diesel_a","timestamp"]}
```

On 2026-12-23, the feed contained 1,493 stations in 444 municipalities. The 79 station identifiers for [Barcelona city](https://energia.serviciosmin.gob.es/ServiciosRestCarburantes/PreciosCarburantes/EstacionesTerrestres/FiltroMunicipio/881) and 804 for [Barcelona province](https://energia.serviciosmin.gob.es/ServiciosRestCarburantes/PreciosCarburantes/EstacionesTerrestres/FiltroProvincia/08) matched the corresponding regional subsets. One Barcelona station had coordinates `0,0`. Its row keeps the prices and returns null for both coordinates.

All linked sources were accessed on 2026-12-23. Capture the page for a reproducible result. Live data and later pages can change between requests.
