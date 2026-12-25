#!/bin/sh
# Create synthetic files in an empty private directory for local-pack.json.
set -eu
umask 077
set -C
out=${1:?supply an existing temporary directory}
cat > "$out/stations.csv" <<'STATIONS'
code;ubication_y;ubication_x;observed
01;41.25;2.25;2001-02-01
02;41.25;2.25;2001-02-02
03;43.25;3.25;2001-02-01
STATIONS
cat > "$out/readings.json" <<'READINGS'
[{"code":"01","value":0,"observed":"2001-02-01"},{"code":"02","value":null,"observed":"2001-02-02"}]
READINGS
cat > "$out/areas.geojson" <<'AREAS'
{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"area":"A","published_day":"2001-02-01"},"geometry":{"type":"Polygon","coordinates":[[[2,41],[3,41],[3,42],[2,42],[2,41]]]}}]}
AREAS
