#!/usr/bin/env bash
# Offline replay of two saved catalog sweeps and the Barcelona clock checks.
# Requires a trusted local manifest and the outputs of check_scale.sh.
set -euo pipefail
umask 077
export GOPROXY=off GOWORK=off LC_ALL=C
export CIVIC_BIN=${CIVIC_BIN:-"$PWD/bin/0.38.0"}
if [[ $# != 4 || ! -f "$1/manifest.json" || ! -d "$2/store" || ! -d "$3" || -e "$4" || -L "$4" ]]; then
  echo 'Usage: bash scripts/check_scaling.sh TRAFFIC_ARCHIVE SCALE_DIRECTORY CATALOG_ROOT NEW_PRIVATE_DIRECTORY' >&2
  exit 2
fi
raw=$1
scale=$2
export CIVIC_MATRIX_ROOT="$(cd "$3" && pwd)"
mkdir -- "$4"
qa=$(cd "$4" && pwd)
export CIVIC_MATRIX_QA="$qa"
mkdir "$qa/data" "$qa/requests"
for s in combined original; do
  if [[ "$s" == combined ]]; then
    catalog="$CIVIC_MATRIX_ROOT/gtfs-rt/catalog"
    id=$(jq -er .combined_catalog.catalog_id "$catalog/inventory.json")
  else
    catalog="$CIVIC_MATRIX_ROOT/portal-catalog"
    id=$(jq -er .catalog_id "$catalog/receipt.json")
  fi
  jq -n --arg id "$id" '{catalog_id:$id,pair_radius_m:1000}' > "$qa/requests/$s-verify.json"
  "$CIVIC_BIN/civic" -store "$catalog/store" verify_catalog -out "$qa/store" \
    < "$qa/requests/$s-verify.json" > "$qa/$s.json"
  jq '{matrix_id,mode:"space_time",limit:1}' "$qa/$s.json" > "$qa/requests/$s.json"
done

run() { "$CIVIC_BIN/civic" -store "$qa/store" "$@"; }
for m in 05 10; do
  jq '{table_id}' "$scale/imports/$m.json" > "$qa/requests/$m-export.json"
  "$CIVIC_BIN/civic" -store "$scale/store" export_parquet -out "$qa/data/$m.parquet" \
    < "$qa/requests/$m-export.json" > "$qa/$m-export.json"
  jq -e --slurpfile ref "$scale/imports/$m.json" \
    '.source.pin==$ref[0].pin and .source.pin.columns==["idTram","data","estatActual"] and .rows==$ref[0].rows' \
    "$qa/$m-export.json" > /dev/null
  jq '.derived_pin' "$qa/$m-export.json" | run import_table -archive "$qa/data/$m.parquet" > "$qa/$m-import.json"
  jq '{table_id,group_by:["estatActual"]}' "$qa/$m-import.json" > "$qa/requests/$m-aggregate.json"
  run aggregate_table < "$qa/requests/$m-aggregate.json" > "$qa/$m-aggregate.json"
  jq '{table_id,group_by:["estatActual"]}' "$scale/imports/$m.json" |
    "$CIVIC_BIN/civic" -store "$scale/store" aggregate_table > "$qa/$m-source-aggregate.json"
  jq -e --slurpfile ref "$qa/$m-source-aggregate.json" \
    '.groups_sha256==$ref[0].groups_sha256' "$qa/$m-aggregate.json" > /dev/null

  # Only the clock column enters the distinct-hour table. No route-to-segment
  # mapping is implied. Drop ambiguous Madrid labels under the test assumption.
  jq -ce --arg m "2024-$m" '
    [.[]|select(.type=="ITINERARIS" and .month==$m)] |
    if length==1 then .[0] | {file,sha256,url,access_date,dataset_id} else error("expected one edition") end' \
    "$raw/manifest.json" > "$qa/$m-ref.json"
  name=$(jq -er '.file | select(test("^2024_[0-9]{2}_[A-Za-z]+_ITINERARIS_ITINERARIS[.]csv$"))' "$qa/$m-ref.json")
  [[ "$name" == "2024_${m}_"* ]]
  src="$raw/raw/$name"
  [[ $(shasum -a 256 "$src" | cut -d' ' -f1) == "$(jq -r '.sha256' "$qa/$m-ref.json")" ]]
  file="$qa/data/$m-hour.csv"
  awk -F, '
    BEGIN {print "timestamp,records"}
    FNR==1 {if ($3!="data") exit 3; next}
    {if(length($3)!=14 || $3~/[^0-9]/) exit 3; h=substr($3,1,10)
     if(h!="2024102702" && !seen[h]++) order[++n]=h}
    END {for(i=1;i<=n;i++) {h=order[i]
      print substr(h,1,4)"-"substr(h,5,2)"-"substr(h,7,2)"T"substr(h,9,2)":00:00,"seen[h]}}' \
    "$src" > "$file"
  jq --arg hash "$(shasum -a 256 "$file" | cut -d' ' -f1)" \
    '{dataset_id:(.dataset_id+"-derived-report-hour"),format:"csv",sha256:$hash,access_date,url}' \
    "$qa/$m-ref.json" | run import_table -archive "$file" > "$qa/$m-hour-import.json"
  jq --slurpfile ref "$qa/$m-hour-import.json" \
    '{stream_left:true,left:{table_id:.table_id,time_fields:["data"],source_timezone:"Europe/Madrid"},
      right:{table_id:$ref[0].table_id,time_fields:["timestamp"],source_timezone:"Europe/Madrid"},
      grain:"hour",limit:2}' "$qa/$m-import.json" > "$qa/requests/$m-hour.json"
  trams="$scale/store/portal-tables/$(jq -er '.source.table_id' "$qa/$m-export.json")/source"
  awk -F, '
    FNR==1 {if (NR!=FNR && $2!="data") exit 3; next}
    NR==FNR {h=substr($3,1,10); if(h!="2024102702") key[h]=1; next}
    {k=substr($2,1,10); if(k=="2024102702"){excluded++; next}
     if(k in key){matched++;shared[k]=1}}
    END {for(k in shared)n++
      printf "{\"pairs\":%d,\"hours\":%d,\"dropped\":%d}\n",matched,n,excluded}' \
    "$src" "$trams" > "$qa/$m-independent.json"
  run join_portals < "$qa/requests/$m-hour.json" > "$qa/$m-hour.json"
  jq -e --slurpfile ref "$qa/$m-independent.json" \
    '.total_pairs==$ref[0].pairs and .matched_buckets==$ref[0].hours and (.left.excluded.invalid_time//0)==$ref[0].dropped' \
    "$qa/$m-hour.json" > /dev/null
done
go test -timeout 5m -count=1 -v ./integration -run '^TestScale(Matrix|TrafficClock)Stdio$' | tee "$qa/scaling.log"
