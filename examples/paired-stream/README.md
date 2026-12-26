# Paired observation masks

Use Python 3.11+ to convert simulated, already screened binary observations from NDJSON on stdin. The script takes no arguments.

```sh
echo '{"id":"x","roster":"ABC","rows":[["A",0,1],["C",1,0],["A",0,1]]}' | python3 -B examples/paired-stream/check.py
```

```json
{"schema":"paired_mask/v1","id":"x","roster":"ABC","before":"1??","after":"??0"}
```

Each line needs exactly three unique keys. The ID matches `[a-z][a-z0-9_]{0,31}`. The roster contains 1–8 distinct letters from A through H in increasing order. Supply 0–64 triples of roster member, period and value. Period and value must be integers 0 or 1. Period 0 is before and 1 is after.

Read each mask in roster order. An absent observation stays `?`. Identical repeats collapse. Conflicting values for one member and period invalidate the line. The first invalid line stops conversion with exit 1 and no output for that line. Earlier results remain on stdout.

Run `python3 -B examples/paired-stream/test_control.py -v` for the offline tests.
