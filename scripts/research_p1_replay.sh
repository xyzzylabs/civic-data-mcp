#!/bin/sh
# Replay from P0 and the original P1 inputs into a new operator workspace.
set -eu
umask 077
if [ "$#" -lt 4 ] || [ "$#" -gt 5 ]; then
    echo 'Usage: research_p1_replay.sh BIN P0 P1 NEW_WORKSPACE [--with-parquet]' >&2
    exit 2
fi
bin=$1
base=$2
p=$3
out=$4
case "${5:-}" in
    ""|--with-parquet) ;;
    *) echo 'Unknown replay option' >&2; exit 2 ;;
esac
py=${PYTHON:-python3}
plan=examples/research/quality-2024-2025.json
pin() { jq -er --arg file "$1" '.sha256[$file]' "$plan"; }
sha() { shasum -a 256 "$1" | cut -d' ' -f1; }
id=$(jq -er .dataset_sha256 "$plan")
quality=$(jq -er .quality_sha256 "$p/report/query.json")
[ "$(sha "$p/report/quality/$quality.json")" = "$quality" ]
[ "$(sha "$plan")" = "$(jq -er .evidence_sha256 "$p/report/quality/$quality.json")" ]
[ ! -e "$out" ] && [ ! -L "$out" ] || { echo 'Choose a new workspace' >&2; exit 2; }
mkdir -m 700 -- "$out"
for name in bicing/summary.json weather/summary.json secondary/summary.json districts/receipt.json power/hourly.csv; do
    [ "$(sha "$p/$name")" = "$(pin "$name")" ] || { echo "Invalid pin for $name" >&2; exit 1; }
done
mkdir "$out/power"
cp "$p"/power/????-??.csv "$out/power/"
"$bin/civic-reanalysis" "$out/power" examples/research/power-2024-2025.json > "$out/power/hourly.csv"
cmp "$out/power/hourly.csv" "$p/power/hourly.csv"
"$py" -B scripts/research_weather.py "$base" "$p/weather" "$out/weather" \
    --manifest-sha256 "$(jq -er .manifest_sha256 "$p/weather/summary.json")"
cmp "$out/weather/summary.json" "$p/weather/summary.json"
bpin=$(jq -er .manifest_sha256 "$p/bicing/summary.json")
if [ "${5:-}" = --with-parquet ]; then
    "$py" -B scripts/research_bicing.py "$base" "$p/bicing" --dataset-sha256 "$id" \
        --manifest-sha256 "$bpin" --out "$out/bicing"
    cmp "$out/bicing/summary.json" "$p/bicing/summary.json"
else
    "$py" -B scripts/research_bicing.py "$base" "$p/bicing" --dataset-sha256 "$id" \
        --manifest-sha256 "$bpin" --verify "$p/bicing" --summary-sha256 "$(pin bicing/summary.json)"
    mkdir "$out/bicing"
    for file in hourly.csv stations.csv.gz summary.json; do
        cp "$p/bicing/$file" "$out/bicing/"
    done
fi
"$bin/civic-districts" -store "$base/store" -dataset-sha256 "$id" \
    -boundary "$base/raw/BarcelonaCiutat_Districtes.json" -out "$out/districts" > "$out/districts.json"
cmp "$out/districts/receipt.json" "$p/districts/receipt.json"
"$py" -B scripts/research_secondary_areas.py --store "$base/store" --dataset-sha256 "$id" \
    --districts "$out/districts" --districts-sha256 "$(pin districts/receipt.json)" \
    --bicing "$out/bicing" --bicing-sha256 "$(pin bicing/summary.json)" --out "$out/secondary"
cmp "$out/secondary/summary.json" "$p/secondary/summary.json"
"$py" -B scripts/research_quality.py "$base" "$out" "$out/report"
diff -qr "$p/report" "$out/report"
"$bin/civic" -store "$out/report" get_research_quality < "$p/report/query.json" > "$out/quality.json"
"$bin/civic-isolate" -store "$base/store" -dataset-sha256 "$id" -key "$p/run.key" \
    -from 0 -hours "$(jq -er .hours "$out/quality.json")" -out "$out/operator" > "$out/view.json"
diff -qr "$p/operator" "$out/operator"
echo "Verified quality $quality and the complete isolated view."
