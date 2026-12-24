# Hourly weather at Dispensari

The Port of Barcelona publishes ten-minute readings from station 01,
Dispensari Bosch i Alsina. This independent source provides station
context for a [spatial query](spatial.md). A 500 m radius around the
example centre applies only to noise and Bicing. The station is outside
that circle according to the [port network map](https://datawrapper.dwcdn.net/H7q3X/8/).
No interpolation or automatic substitution takes place.

## April 2025 coverage

| Source | Complete local hours | Rule | Hours with precipitation above zero |
|---|---:|---|---:|
| Port, Dispensari | 720 / 720 | Six numeric records per variable | 16 |
| XEMA, each of D5, X4 and X8 | 48 / 720 | Two validated half-hours per variable | 0 of 48 |

The port file has no per-reading validation flag. Its complete hours
measure numeric availability. XEMA explicitly publishes validation status
and the reader requires V. The [XEMA result](spatial.md#april-xema-check)
therefore has a different quality criterion. Preserve that distinction.
Missing precipitation is never counted as zero. See the [wet and dry hour
comparison](comparison.md) for a joint example with Bicing and noise.

## Prepare the port CSV

The [2025 resource and field dictionary](https://opendata.portdebarcelona.cat/es/dataset/estacio-meteorolgica-dispensari-bosch-i-alsina/resource/bad65a6a-5e3a-476d-92fc-39d4c1cfc0db)
identify the annual file, UTC clock and aggregation fields. The following
pin describes the original bytes captured on 2026-12-18. Use your own
trusted pin if the file changes. Keep the CSV outside Git.

```json
{
  "access_date": "2026-12-18",
  "inputs": [{
    "file": "2025_01-dispensari_opd_10m.csv",
    "url": "https://opendata.portdebarcelona.cat/dataset/65312eb7-4435-4675-b2ac-854db48c44a1/resource/bad65a6a-5e3a-476d-92fc-39d4c1cfc0db/download/2025_01-dispensari_opd_10m.csv",
    "catalogue": "https://opendata.portdebarcelona.cat/es/dataset/estacio-meteorolgica-dispensari-bosch-i-alsina/resource/bad65a6a-5e3a-476d-92fc-39d4c1cfc0db",
    "sha256": "c45e144af4a8f4145ec119bed174b1c6ce8c578ab8a6d0bf51f208357b7afaa5"
  }]
}
```

Set `CIVIC_PORT_CSV` and `CIVIC_PORT_PINS` to the local CSV and pin
document. Set `store` to the private snapshot directory. No live endpoint
is required during import or queries.

```sh
work=$(mktemp -d)
bin/civic -store "$store" import -manifest "$CIVIC_PORT_PINS" \
  -archive "$CIVIC_PORT_CSV" -month 2025-04 > "$work/port.json"
export CIVIC_PORT_ID=$(jq -er .snapshot_id "$work/port.json")
jq -n --arg id "$CIVIC_PORT_ID" \
  '{snapshot_id:$id, start:"2025-04-01T00:00:00+02:00",
    end:"2025-05-01T00:00:00+02:00", timezone:"Europe/Madrid", grain:"hour"}' \
  > "$work/window.json"
bin/civic -store "$store" get_weather_coverage < "$work/window.json" > "$work/coverage.json"
jq '{hours,stations}' "$work/coverage.json"
jq '{evidence_id}' "$work/coverage.json" | bin/civic -store "$store" get_evidence
```

`get_weather_coverage` accepts a port or regional XEMA snapshot for
a single month. It reports each station separately. `complete_hours`
requires both measures. Positive and zero hours use available precipitation
only. Slot counts distinguish values without a flag field in the port
schema (`usable_unflagged`), validated XEMA observations (`valid`),
absent rows, absent or rejected XEMA flags and numeric defects. Use a
separate request for each source and the same window for comparisons.

## Check the joint result

With the four municipal IDs exported as in the [spatial example](spatial.md),
query a wet hour or run the optional fixed-capture comparison.

```sh
jq -n '{
  noise_snapshot_id:env.CIVIC_LEVEL_ID, equipment_snapshot_id:env.CIVIC_EQUIPMENT_ID,
  status_snapshot_id:env.CIVIC_STATUS_ID, info_snapshot_id:env.CIVIC_INFO_ID,
  weather_snapshot_id:env.CIVIC_PORT_ID, weather_station:"dispensari",
  lat:41.387, lon:2.17, radius_m:500, crs:"EPSG:4326",
  start:"2025-04-26T21:00:00+02:00", end:"2025-04-26T22:00:00+02:00",
  timezone:"Europe/Madrid", grain:"hour"
}' | bin/civic -store "$store" query_spatial
CIVIC_STORE="$store" CIVIC_BIN="$PWD/bin" go test -count=1 -v ./integration \
  -run '^TestPortReferenceStdio$'
```

The captured hour has 14.705 °C and 3.8 mm at Dispensari. The circle
has 60 numeric minute values from one noise monitor and 172 available
bikes across 16 stations with fresh reports. This example establishes
data availability. It does not estimate an effect of weather.

## Clock and quality assumptions

- Treat `TIMESTAMP` as the UTC **end** of the ten-minute reading.
  The dictionary specifies UTC but does not state the endpoint convention.
  The [2025 port report, tables 13–15](https://www.portdebarcelona.cat/sites/default/files/content/file/2026/10/13/98/informe_meteo_anual_pdb_2025.pdf#page=24)
  supports the interpretation. For example, the April 4 peak gust at
  10:45 matches the 10:50 record (10.49 m/s, 63.92°). The 10:40 record
  has 9.83 m/s. The April 26 peak minute at 19:25 had 0.4 mm, more than
  the entire 19:20 record (0.3 mm). The 19:30 record had 1.5 mm.
- For each local elapsed hour, select readings ending at minutes 10,
  20, 30, 40, 50 and the next hour's 00. The April sample has 4,320
  distinct UTC labels from March 31 at 22:10 through April 30 at 22:00.
  Average the six `TEM_Avg` means in °C and sum six `PLU_Tot` amounts
  in mm, independently. `PRE_Avg` is pressure. No rounding occurs
  before aggregation. Missing or unusable readings leave the affected
  variable null. Reported digits do not imply instrument accuracy.
- The resulting monthly temperature mean rounds to 16.2 °C and
  precipitation totals 8.4 mm, matching the published April summary.
  Treating labels as starts instead would give 17 wet hours, with
  3.6 mm at the peak. Coverage and monthly rainfall would stay unchanged.
- The import accepts a bounded UTF-8 annual file with the tested header,
  up to 8 MiB, 60,000 rows and lines under 4 KiB. Duplicate in-window
  timestamps or off-grid samples fail the import. The annual file starts
  in February with a short period of one-minute readings. Rows outside
  the selected month are counted and excluded before the cadence check.
  This check establishes no coverage for other months.

The port data, including the hourly transformations above, are attributed
to Autoritat Portuària de Barcelona under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/).
Project code is MIT. Source links and licence information were checked
on 2026-12-18.
