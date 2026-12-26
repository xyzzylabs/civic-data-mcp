#!/usr/bin/env bash
# Offline capacity check using the operator's eight archived TRAMS files.
# No traffic interpretation, forecast field, network request or collector.
set -euo pipefail
umask 077
export GOPROXY=off GOWORK=off
export CIVIC_BIN=${CIVIC_BIN:-"$PWD/bin/0.56.0"}
if [[ $# != 2 || ! -f "$1/manifest.json" || -e "$2" || -L "$2" ]]; then
  echo 'Usage: bash scripts/check_scale.sh ARCHIVE_DIRECTORY NEW_PRIVATE_DIRECTORY' >&2
  exit 2
fi
raw=$1
mkdir -- "$2"
qa=$(cd "$2" && pwd)
mkdir "$qa/imports" "$qa/pins" "$qa/requests"
for month in 05 06 07 08 09 10 11 12; do
  row=$(jq -ce --arg m "2024-$month" '
    [.[] | select(.type=="TRAMS" and .month==$m)] |
    if length==1 then .[0] else error("expected one TRAMS edition") end' "$raw/manifest.json")
  file=$(jq -er '.file | select(test("^2024_[0-9]{2}_[A-Za-z]+_TRAMS_TRAMS[.]csv$"))' <<<"$row")
  [[ "$file" == "2024_${month}_"* ]]
  jq '{dataset_id,format:"csv",url,access_date,sha256,columns:["idTram","data","estatActual"]}' \
    <<<"$row" > "$qa/pins/$month.json"
  "$CIVIC_BIN/civic" -store "$qa/store" import_table -archive "$raw/raw/$file" \
    < "$qa/pins/$month.json" > "$qa/imports/$month.json"
  jq -e --argjson source "$row" '.rows==$source.raw_data_rows and .bytes==$source.bytes' \
    "$qa/imports/$month.json" > /dev/null
done

run() { "$CIVIC_BIN/civic" -profile geo -store "$qa/store" "$1"; }
jq -s '{left:{table_ids:.[0:4]|map(.table_id),columns:["idTram"]},
        right:{table_ids:.[4:]|map(.table_id),columns:["idTram"]},
        mode:"shared_key",limit:3}' "$qa"/imports/*.json > "$qa/requests/first.json"
run check_compatibility < "$qa/requests/first.json" > "$qa/first.json"
jq -e '.status=="matched" and .candidate_keys==["idTram"] and .total_pairs>=3' "$qa/first.json" > /dev/null
jq '.request + {offset:(.total_pairs-3)}' "$qa/first.json" > "$qa/requests/infer.json"
run check_compatibility < "$qa/requests/infer.json" > "$qa/infer.json"
jq -e '.join' "$qa/infer.json" > "$qa/requests/pair.json"
run join_portals < "$qa/requests/pair.json" > "$qa/pair.json"
jq -e --slurpfile ref "$qa/infer.json" \
  '.result_sha256==$ref[0].join_result_sha256 and (.matches|length)==3 and (.next_offset==null)' \
  "$qa/pair.json" > /dev/null
for side in left right; do
  jq --arg s "$side" '{table_ids:.[$s].table_ids,group_by:["estatActual"]}' \
    "$qa/requests/pair.json" > "$qa/requests/$side.json"
  run aggregate_table < "$qa/requests/$side.json" > "$qa/$side.json"
done
CIVIC_SCALE_QA="$qa" go test -timeout 5m -count=1 -v ./integration -run '^TestScaleTrafficStdio$' | tee "$qa/scale.log"
