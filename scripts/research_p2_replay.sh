#!/bin/sh
# macOS operator rehearsal. The measurement pass gets only a locked input
# inventory and the views. The private mappings stay outside its input tree.
set -eu
umask 077
if [ "$#" -ne 8 ]; then
    echo 'Usage: research_p2_replay.sh BIN P0 P1 P2 NEW_WORKSPACE EXPECTED_VERIFICATION_SHA256 PARTITIONS WINDOWS' >&2
    exit 2
fi
bin=$1
base=$2
p1=$3
p2=$4
dest=$5
want=$6
partitions=$7
windows=$8
sha() { shasum -a 256 "$1" | cut -d' ' -f1; }
[ "$(sha "$p2/verification/verification.json")" = "$want" ] || {
    echo 'Unexpected verification digest' >&2
    exit 1
}
[ ! -e "$dest" ] && [ ! -L "$dest" ] || { echo 'Choose an unused workspace' >&2; exit 2; }
mkdir -m 700 -- "$dest"
"$bin/civic-freeze" -store "$base/store" -quality-store "$p1/report" \
    -plan "$partitions" -out "$dest/freeze"
diff -qr "$p2/freeze" "$dest/freeze"
lock=$(python3 -B scripts/research_trial.py lock --bin "$bin" --store "$base/store" \
    --partitions "$partitions" --windows "$windows" \
    --quality "$p1/report" --freeze "$dest/freeze" --keys "$p2/keys" --out "$dest/locked")
[ "$lock" = "$(jq -er .lock_sha256 "$p2/verification/verification.json")" ] || {
    echo 'Check build digests, operator script, run keys and input versions' >&2
    exit 1
}
diff -qr "$p2/locked" "$dest/locked"
mkdir -m 700 "$dest/runner"
cp "$dest/locked/lock.json" "$dest/locked/windows.json" "$dest/runner/"
for view in "$dest"/locked/*/view; do
    name=$(basename "$(dirname "$view")")
    mkdir -m 700 "$dest/runner/$name"
    cp -R "$view" "$dest/runner/$name/"
done
result=$(python3 -B scripts/research_trial.py run --bin "$bin" --locked "$dest/runner" \
    --lock-sha256 "$lock" --out "$dest/result")
[ "$result" = "$(jq -er .result_sha256 "$p2/verification/verification.json")" ] || {
    echo 'Paired receipt changed' >&2
    exit 1
}
diff -qr "$p2/result" "$dest/result"
actual=$(python3 -B scripts/research_trial.py verify --bin "$bin" --store "$base/store" \
    --locked "$dest/locked" --lock-sha256 "$lock" --result "$dest/result" \
    --result-sha256 "$result" --out "$dest/verification")
[ "$actual" = "$want" ] || { echo 'Reconciliation changed' >&2; exit 1; }
diff -qr "$p2/verification" "$dest/verification"
jq '{status,rows,both_usable,windows:[.windows[] | {name,hours,rows,both_usable}]}' "$dest/verification/verification.json"
