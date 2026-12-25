# Find a local dataset

`search_datasets` looks up datasets and installed editions offline. The full build includes 38 dataset and feed descriptions from the [Barcelona pack](../internal/packs/barcelona.json). On the universal host, enable `discovery` and [select the relevant packs](modules.md#select-regional-metadata) to search those descriptions. Installed tables can also supply names and aliases through their [profiles](packs.md).

Use the same JSON arguments with the CLI and MCP. Choose `en`, `es`, `ca` or `ru` for aliases. Check the returned editions and parser before assuming data is installed.

The [mobility inventory](local-readiness.md) includes the three nested stores. Use `editions[].access` to identify a reader, its dependencies and any unresolved requirements. The [shared vocabulary](../internal/catalog/mobility.go) also drives the planner. For example, `{"query":"пробки","language":"ru","month":"2024-10"}` selects TRAMS. The same catalogue identity can occur as a standalone table and a prepared traffic snapshot.

## Filter by municipality

Use `list_cities` for the configured list. Pass `city` to `search_datasets` to limit
matches to one municipality. Without this field, installed profiles in other
cities can make a previously unique topic ambiguous. For a school directory,
use `edition_year` with its first year. For a monthly release, use `month`.
See [Catalonia coverage and replay](catalonia.md).

## Search terms

| Find | English | Spanish | Catalan |
|---|---|---|---|
| Noise levels | noise | ruido | soroll |
| Monitor locations | noise sensor locations | ubicaciones de sonómetros | ubicacions de sonòmetres |
| Daily weather | daily weather | meteorología diaria | meteorologia diària |
| XEMA | XEMA | XEMA | XEMA |
| Dispensari | port weather | meteorología del puerto | meteorologia del port |
| [NASA POWER](power.md) after import | weather reanalysis | reanálisis meteorológico | reanàlisi meteorològica |
| Both hourly station sources | hourly weather | meteorología horaria | meteorologia horària |
| Bike availability | bike availability | disponibilidad de bicicletas | disponibilitat de bicicletes |
| Station locations | station locations | ubicación de estaciones | ubicació de les estacions |

The following terms identify individual sources. Use broader terms such as
`traffic`, `air quality` or `public holidays` to find related datasets.

| English | Spanish | Catalan |
|---|---|---|
| road traffic | estado del tráfico | estat del trànsit |
| road geometry | geometría de tramos | geometria de trams |
| travel times | tiempos de viaje | temps de trajecte |
| traffic counter locations | ubicación de aforos | ubicació dels aforaments |
| traffic counts | datos de aforo | dades d'aforament |
| districts | distritos | districtes |
| streets | callejero | carrers |
| building addresses | direcciones | adreces |
| landmarks | puntos de interés | punts d'interès |
| municipal air quality | calidad del aire municipal | qualitat de l'aire municipal |
| electricity consumption | consumo eléctrico | consum elèctric |
| municipal incidents | incidencias municipales | incidents municipals |
| city cultural events | agenda cultural municipal | agenda cultural municipal |
| sports events | eventos deportivos | esdeveniments esportius |
| municipal holidays | festivos municipales | festius municipals |
| city festivals | fiestas de la ciudad | festes de la ciutat |
| festival attendance | asistencia a festivales | assistència a festivals |
| La Mercè | La Mercè | La Mercè |
| Grec Festival | Festival Grec | Festival Grec |
| auditoriums | auditorios | auditoris |
| weather stations | estaciones meteorológicas | estacions meteorològiques |
| weather variables | variables meteorológicas | variables meteorològiques |
| regional air quality | calidad del aire regional | qualitat de l'aire regional |
| regional holidays | festivos autonómicos | festius autonòmics |
| local holidays | festivos locales | festius locals |
| Catalonia cultural events | agenda cultural de Cataluña | agenda cultural de Catalunya |
| port passengers | pasajeros del puerto | passatgers del port |
| port vessels | buques del puerto | vaixells del port |
| concert venues | recintos de conciertos | recintes de concerts |
| football results | resultados de fútbol | resultats de futbol |

```sh
# Set store to your local snapshot directory.
echo '{"query":"qualitat de l’aire","language":"ca","publisher":"Open Data BCN"}' |
  bin/civic -store "$store" search_datasets
echo '{"query":"bicing","language":"en"}' | bin/civic -store "$store" search_datasets
echo '{"query":"disponibilidad de bicicletas","language":"es","month":"2025-04"}' |
  bin/civic -store "$store" search_datasets
echo '{"query":"ubicació de les estacions","language":"ca","month":"2025-04"}' |
  bin/civic -store "$store" search_datasets
```

- A broad term like `bicing` returns both status and station information.
  `total` counts distinct datasets across all pages. `ambiguous` flags multiple
  dataset IDs, including when a page shows just one.
- Without `month`, an empty store still shows matches from the active catalog with
  `edition_count: 0` and `editions: []`. Synthetic fixtures are excluded.
  With `month`, monthly releases and daily MITMS files are filtered to that month. Annual gauge profiles can supply a monthly view within the same year.
  Omit the filter to include whole files such as annual statistics, lookup
  tables and catalogue responses. An empty edition month indicates that the
  importer kept the whole file. It carries no guarantee of coverage.
  Use the optional `publisher` filter for `Ajuntament de Barcelona` or `Open Data BCN`.
  Use `Generalitat de Catalunya` for all regional profiles, `Meteocat` for
  XEMA and its dictionaries, or the exact publisher in a match.
  `Port de Barcelona` covers [Dispensari](port-weather.md), passenger and
  vessel traffic. `EICUB` selects the direct concert feed. `Fixture Download`
  selects league results. An unfiltered `weather` search can match all three
  station and weather publishers. Use `NASA POWER` or `MERRA-2` explicitly for gridded estimates.
- `editions` lists parsers, transforms, local snapshot IDs, distribution IDs,
  capture dates, source references, available UTC bounds and SHA-256
  digests. `native-ckan/v1` and `native-socrata/v1` identify metadata
  captures. A metadata response contributes an edition even if the data
  it describes is missing. Regional air quality in the verified capture
  consists of grouped record counts. The municipal file holds readings.
  Search checks manifest integrity and backing file presence. Measurement
  queries verify the archive and index contents. If multiple editions match,
  inspect their provenance before choosing a `snapshot_id`. For minute
  extrema choose `hour-extrema/v1` or `hour-laeq/v1`. For hourly noise
  comparisons use `hour-laeq/v1`.
- The period filter runs before pagination. `limit` defaults to 10 and allows
  up to 20 entries. One edition or one metadata-only match consumes an entry.
  Editions are grouped by dataset and sorted by descending month, then by
  snapshot ID. A dataset can continue on another page. Send `next_cursor` as
  `cursor` with the same arguments until the returned string is empty.
  Restart if the matching inventory changes.

## Language coverage

The [matcher](../internal/catalog/aliases.go) reads aliases from the active catalog and imported profiles. Case,
common accents, punctuation and extra spaces are normalized. An alias can
have `Barcelona` before or after it. Complete publisher titles, package names
and dataset IDs are recognized independently of the dictionary. Unknown
phrases return an empty list. Unsupported languages return `invalid_request`.

For another term in a supported language, update `catalog[].aliases` in the [Barcelona pack](../internal/packs/barcelona.json) or the relevant source profile. City spellings belong in `city_aliases`. A new language also requires updating the accepted codes in Go. Test identity, accents, ambiguous terms and unknown phrases. Keep time
filters in `month`. Natural-language date parsing and automatic translation
are outside this tool's scope.

## Catalogue attribution

The [three municipal place references](places.md) use the publisher dataset IDs,
local English display titles and distribution details accessed on 2026-12-23.
The table profile of an installed pack retains its own publisher, title and aliases.

Original CKAN names and titles retain publisher spelling. Socrata profiles
use their ID as the name. The two direct feeds use stable local identifiers
and keep their edition URLs in the imported manifests.

- [Port de Barcelona, Dispensari Bosch i Alsina](https://opendata.portdebarcelona.cat/es/dataset/estacio-meteorolgica-dispensari-bosch-i-alsina/resource/bad65a6a-5e3a-476d-92fc-39d4c1cfc0db), accessed 2026-12-18.
  The profile retains the Spanish title, original package slug and dataset UUID.

- [XEMA](https://analisi.transparenciacatalunya.cat/d/nzvn-apee), accessed 2026-12-18.
  The regional profile uses its Socrata ID for both dataset ID and name.

- [Open Data BCN, Ajuntament de Barcelona](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_search),
  captured 2026-05-13. The original English titles, Catalan package names
  and UUIDs come from this catalogue. `metadata_url` uses the catalogue's
  package lookup template. Check distribution terms separately.
- [datos.gob.es publisher catalogue](https://datos.gob.es/apidata/catalog/dataset/publisher/L01080193.json),
  captured 2026-06-30. Spanish titles are additional search aliases for
  the same municipal datasets. These catalogue references describe the
  source. Each prepared edition has its own capture date and provenance.
- [Port de Barcelona catalogue](https://opendata.portdebarcelona.cat/api/3/action/package_search),
  captured 2026-05-13, supplies the passenger and vessel titles and IDs.
- The [Catalonia catalogue](https://analisi.transparenciacatalunya.cat/api/catalog/v1?domains=analisi.transparenciacatalunya.cat&only=datasets),
  captured 2026-05-13, supplies the regional cultural agenda profile.
  [Station](https://analisi.transparenciacatalunya.cat/api/views/yqwd-vj5e),
  [variable](https://analisi.transparenciacatalunya.cat/api/views/4fb2-n3yi),
  [air](https://analisi.transparenciacatalunya.cat/api/views/tasf-thgu),
  [regional](https://analisi.transparenciacatalunya.cat/api/views/yf2b-mjr6)
  and [local holiday](https://analisi.transparenciacatalunya.cat/api/views/b4eh-r8up)
  metadata were captured 2026-12-18.
- `eicub-concerts` identifies the [direct concert indicators](https://dades.eicub.net/api/1/dades_recintes_concerts_gran_aforament?&format=csv&delimiter=,&encoding=UTF-8&data_format=long&Any=2024)
  captured 2026-12-18. The name and title reference the [municipal
  catalogue entry](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=ae47c8bb-d19e-43c0-8a7e-c1a78592f56c)
  from 2026-05-13 with the same CSV filename and size. Byte equivalence
  across endpoints is unverified.
- `fixture-laliga-barcelona` groups the third-party
  [2023/24](https://fixturedownload.com/view/json/la-liga-2023/fc-barcelona)
  and [2024/25](https://fixturedownload.com/view/json/la-liga-2024/fc-barcelona)
  pages captured 2026-12-18. Its display title omits the season and the
  metadata link points to the second page. Use each edition URL to identify
  the correct season.

- [MITMS](https://movilidad-opendata.mitma.es/), checked 2026-12-24. The local ID `mitms-district-trips` identifies [district flows](mitms-flows.md). The Barcelona pack and generic portal directory have separate scopes and counts.
