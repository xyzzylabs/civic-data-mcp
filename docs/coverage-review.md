# Field review for sample-based coverage

All publisher links below refer to material captured on **2026-12-23**.
The review used saved field descriptions from the Generalitat catalogue
([first page](https://analisi.transparenciacatalunya.cat/api/catalog/v1?domains=analisi.transparenciacatalunya.cat&only=datasets&limit=500&offset=0&order=dataset_id),
[second page](https://analisi.transparenciacatalunya.cat/api/catalog/v1?domains=analisi.transparenciacatalunya.cat&only=datasets&limit=500&offset=500&order=dataset_id)),
package notes from [Barcelona](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_search?rows=1000&sort=name%20asc)
and [AOC](https://dadesobertes.seu-e.cat/api/3/action/package_search?rows=1000&sort=name%20asc),
and the original and expanded page captures. A sample can expose a problematic value
without establishing its frequency in the whole dataset.

`ReviewFields` applies these decisions separately from field detection.
Replay of an earlier catalogue retains its original field choices. The rules
are scoped by portal and dataset ID. Recheck them when the schema changes.

## Decisions affecting automatic selection

| Source | Evidence | Planning decision |
| --- | --- | --- |
| [Agricultural holdings](https://analisi.transparenciacatalunya.cat/d/iqpi-zasj) | The publisher defines `data_naix` as the holder's birth year and `campanya` as the DUN campaign year. | Select `campanya` explicitly. Missing campaign years give no time evidence. |
| [Territorial indicators](https://analisi.transparenciacatalunya.cat/d/8aaj-ypcb) | The description of `any` reads “Any de creació de l’indicador”. | Require manual review. Indicator creation can precede or follow the period measured. |
| [Ornamental fountains](https://opendata-ajuntament.barcelona.cat/data/dataset/fonts-ornamentals) | The [DataStore response](https://opendata-ajuntament.barcelona.cat/data/api/3/action/datastore_search?limit=5&offset=0&resource_id=e395404f-371f-4908-bea1-a5383f6eebc5&sort=_id+asc) types `CODI` as a timestamp. The name means code and the package identifies no observation date. | Require manual review. Neither timestamp formatting nor the resource edition establishes event time. |
| [Archive register](https://analisi.transparenciacatalunya.cat/d/q8hv-6y23) | The `data_registre` description says archives created before 2010 receive the generic date 29/04/2010 under Decree 190/2009. | Exclude that day before aggregating by period. This conservative rule may also exclude a genuine registration that day. |
| [Manlleu property inventory](https://dadesobertes.seu-e.cat/dataset/manlleu-patrimoni-de-bens-immobles) | The larger sample mixes midnight, 22:00 and 23:00 without UTC offsets. | Confirm the publisher timezone and calendar-day convention before joining. |

## Additional evidence and cautions

- The coordinate descriptions for [census indicators](https://analisi.transparenciacatalunya.cat/d/375x-2wzk),
  [territorial indicators](https://analisi.transparenciacatalunya.cat/d/8aaj-ypcb)
  and [quarterly](https://analisi.transparenciacatalunya.cat/d/j8h8-vxug),
  [annual](https://analisi.transparenciacatalunya.cat/d/txkt-yjtq) and
  [protected housing](https://analisi.transparenciacatalunya.cat/d/v8i4-fa4q)
  refer to municipalities. A shared point gives no evidence that individual
  sites are adjacent. A year can contain multiple quarterly observations.
- [Tarragona incident notes](https://dadesobertes.seu-e.cat/dataset/tarragona-actuacions-de-la-brigada)
  say incidents without coordinates are placed at city hall. Nearby points can
  therefore include incidents elsewhere in the municipality.
- The [traffic light inventory](https://opendata-ajuntament.barcelona.cat/data/dataset/infraestructures-inventari-semafors)
  sample contains `1900-01-01` in `Data_Alta`. The [camera](https://opendata-ajuntament.barcelona.cat/data/dataset/infraestructures-inventari-cameres),
  [crossing](https://opendata-ajuntament.barcelona.cat/data/dataset/infraestructures-inventari-pas-vianants),
  [sign](https://opendata-ajuntament.barcelona.cat/data/dataset/infraestructures-inventari-senyals)
  and [sign support](https://opendata-ajuntament.barcelona.cat/data/dataset/infraestructures-inventari-suports)
  samples contain `2000-01-01`. The catalogue does not confirm that either
  date is a placeholder. Automatic plans conservatively exclude both dates
  in these five inventories. The raw sample and parser counts retain them.
  Omit `exclude_suspect_dates` in a manual join to check sensitivity.
- Treat `DATA_EXPLO` in [ordinary](https://opendata-ajuntament.barcelona.cat/data/dataset/terrasses-comercos-vigents)
  and [exceptional](https://opendata-ajuntament.barcelona.cat/data/dataset/aut-terrasses-excep-decret-21-5)
  terrace permits as a snapshot label. Each sample has one date. The permit
  validity interval remains unknown from that field alone.
- [Prescribed burns](https://analisi.transparenciacatalunya.cat/d/metd-yv3q)
  declare `data_crema` as a date. The sampled timestamps all show midnight
  UTC. Inferring an actual hour of ignition would require further evidence.
- [Catalan](https://analisi.transparenciacatalunya.cat/d/yqwd-vj5e) and
  [Barcelona](https://opendata-ajuntament.barcelona.cat/data/dataset/metadades-estacions-meteorologiques)
  weather station records concern the stations. Their start dates cannot
  establish hourly readings. [Telecommunications](https://analisi.transparenciacatalunya.cat/d/8anv-dihv)
  use an administrative approval date.
- [Earlier](https://analisi.transparenciacatalunya.cat/d/6rmj-sr5j) and
  [later](https://analisi.transparenciacatalunya.cat/d/qkea-bw4p) EU funding
  records use the payment accounting year. [School records](https://analisi.transparenciacatalunya.cat/d/e2ef-eiqj)
  and [place allocations](https://analisi.transparenciacatalunya.cat/d/wjaf-jxmt)
  use the starting year of the academic year. [Sanitation systems](https://analisi.transparenciacatalunya.cat/d/k288-dig3)
  use a year-end snapshot or the latest update for the current year.
