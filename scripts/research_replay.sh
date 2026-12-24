#!/bin/sh
# Rebuild a release from archived bytes and an independently retained ID.
# Dependencies are civic, jq and bsdtar with 7z support. No network is used.
set -eu
umask 077
if [ "$#" -lt 6 ] || [ "$#" -gt 7 ]; then
    echo 'Usage: research_replay.sh CIVIC INPUTS PLAN KEY NEW_STORE EXPECTED_SHA256 [WORKERS]' >&2
    exit 2
fi
binary=$1
inputs=$2
plan=$3
key=$4
dest=$5
want=$6
workers=${7:-1}
case "$want" in
    ''|*[!0-9a-f]*) echo 'Expected a lowercase SHA-256' >&2; exit 2 ;;
esac
[ "${#want}" = 64 ] || exit 2
[ ! -e "$dest" ] && [ ! -L "$dest" ] || { echo 'Choose a new store' >&2; exit 2; }
mkdir -m 700 -- "$dest"
"$binary" -store "$dest" prepare_research -inputs "$inputs" -manifest "$plan" \
    -key "$key" -workers "$workers" > "$dest/build.json"
jq -e --arg want "$want" '.dataset_sha256 == $want' "$dest/build.json" >/dev/null ||
    { echo 'Rebuilt dataset differs from the expected SHA-256' >&2; exit 1; }
printf '{"dataset_sha256":"%s"}\n' "$want" > "$dest/query.json"
"$binary" -store "$dest" get_research_coverage < "$dest/query.json" > "$dest/verified.json"
cmp "$dest/build.json" "$dest/verified.json"
jq '{dataset_sha256,index_id,engine_version,schema,cells,hours,cell_hours}' "$dest/verified.json"
