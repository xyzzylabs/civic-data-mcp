#!/bin/sh
# Offline overview of one explicitly selected POWER month across the city library.
set -eu
store=${1:?Usage: sh examples/power-coverage.sh STORE [YYYY-MM]}
month=${2:-2025-04}
civic=${CIVIC_BIN:-./bin}/civic

inventory=$(printf '{}\n' | "$civic" -store "$store" list_cities)
cities=$(printf '%s\n' "$inventory" | jq -er '.cities[].city')
collect() {
  for city in $cities; do
    request=$(jq -cn --arg city "$city" --arg month "$month" \
      '{city:$city,month:$month,datasets:["NASA POWER"]}')
    plan=$(printf '%s\n' "$request" | "$civic" -store "$store" plan_query)
    if ! args=$(printf '%s\n' "$plan" | jq -ce 'select(.status=="ready" and .tool=="get_weather_coverage") | .weather_arguments'); then
      printf '%s\n' "$plan" | jq -c --arg city "$city" '{city:$city,status:"unavailable",issues}'
      continue
    fi
    result=$(printf '%s\n' "$args" | "$civic" -store "$store" get_weather_coverage)
    printf '%s\n' "$result" | jq -ce --arg city "$city" '
      select(.reanalysis.city==$city and (.stations|length)==1)
      | .stations[0] as $v
      | {city:$city,status:"checked",hours,temperature_hours:$v.temperature_hours,
         precipitation_hours:$v.precipitation_hours,complete_hours:$v.complete_hours,
         incomplete_hours:$v.incomplete_hours,positive_hours:$v.positive_precipitation_hours,
         zero_hours:$v.zero_precipitation_hours,series_sha256:.reanalysis.series_sha256,
         snapshot_id:.request.snapshot_id,evidence_id}'
  done
}
# Collect before printing. A failed verification cannot be mistaken for a
# successful report of fewer cities.
rows=$(collect)
printf '%s\n' "$rows" | jq -s --arg month "$month" '
  sort_by(.city) as $cities
  | map(select(.status=="checked")) as $valid
  | {month:$month,cities:($cities|length),checked:($valid|length),
     full_coverage:($valid|map(select(.complete_hours==.hours))|length),
     distinct_series:($valid|map(.series_sha256)|unique|length),
     city_hours:($valid|map(.hours)|add // 0),
     complete_city_hours:($valid|map(.complete_hours)|add // 0),
     results:$cities}'
