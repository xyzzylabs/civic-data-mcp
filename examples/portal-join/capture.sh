#!/bin/sh
# Fetch the two public Barcelona queries, then print an offline join request.
# Run from the repository root with a private store.
set -eu
store=${1:?usage: sh examples/portal-join/capture.sh PRIVATE_STORE}
civic=${CIVIC:-bin/civic}

capture_pages() {
  query=$(cat "$1")
  ids='[]'
  for page_number in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16; do
    page=$(printf '%s\n' "$query" | "$civic" -store "$store" -online capture_portal)
    id=$(printf '%s\n' "$page" | jq -er .capture_id)
    ids=$(jq -cn --argjson ids "$ids" --arg id "$id" '$ids + [$id]')
    if printf '%s\n' "$page" | jq -e '.more == false' >/dev/null; then
      printf '%s\n' "$ids"
      return 0
    fi
    query=$(printf '%s\n' "$page" |
      jq -ce 'select(.next_offset != null) | .request + {offset: .next_offset}')
  done
  echo "Query exceeded 16 pages. Narrow the filters." >&2
  return 1
}

left=$(capture_pages examples/portal-join/trees.json)
right=$(capture_pages examples/portal-join/air.json)
jq -n --argjson trees "$left" --argjson air "$right" '{
  left: {capture_ids: $trees, columns: ["codi"]},
  right: {capture_ids: $air, columns: ["codi_eoi","contaminant"]},
  grain: "day", pair_radius_m: 2500, require_complete: true, limit: 20
}'
