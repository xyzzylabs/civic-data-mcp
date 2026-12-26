#!/usr/bin/env bash
# Replay only checked-in synthetic inputs through the two installed commands.
set -euo pipefail
bin=$1
temporal=cmd/civic-temporal-audit/testdata
"$bin/civic-temporal-audit" -roster "$temporal/roster.txt" \
  -start 10000 -end 12700 -bin-seconds 900 -max-age-seconds 900 \
  < "$temporal/rows.txt" | cmp - "$temporal/expected.json"

clock=cmd/civic-clock-audit/testdata
for sample in positive negative; do
  "$bin/civic-clock-audit" -zone Europe/Madrid -cadence-seconds 3600 \
    -max-delay-seconds 30 < "$clock/$sample.txt" | cmp - "$clock/$sample.json"
done
