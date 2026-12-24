# Barcelona noise import

The first verified profile is the Ajuntament de Barcelona one-minute
LAeq export. The [catalogue](https://datos.gob.es/es/catalogo/l01080193-datos-de-la-red-de-monitorizacion-del-ruido-ambiental-de-la-ciudad-de-barcelona)
describes the dataset. The municipal distribution URL below identifies
the original file. Both references come from the capture dated 2026-12-18.
The final redirect URL, precise capture time and redistribution rights
were not recorded in the supplied pins. Keep the original ZIP private.
A new download could have different bytes.

Use `-levels` at import for a separate [spatial](spatial.md) index with
minute extrema. Use `-energy` for extrema and complete hourly LAeq at
each monitor, as used in [period comparisons](comparison.md). Choose
one profile per import. The default and earlier receipts remain usable.

## Operator inputs

Set `CIVIC_ARCHIVE` to the absolute path of the original ZIP and
`CIVIC_MANIFEST` to a trusted local JSON file. The operator independently
establishes the expected hash. The importer accepts the following document
or a larger list with exactly one matching basename.

```json
{
  "access_date": "2026-12-18",
  "inputs": [
    {
      "file": "2025_04Abr_XarxaSoroll_EqMonitor_Dades_1Min.zip",
      "url": "https://opendata-ajuntament.barcelona.cat/data/dataset/919d1ce6-6d42-4feb-b2db-3a68ff065b7c/resource/78c79eb4-d558-48f3-a436-1ccb12962ade/download",
      "catalogue": "https://datos.gob.es/es/catalogo/l01080193-datos-de-la-red-de-monitorizacion-del-ruido-ambiental-de-la-ciudad-de-barcelona",
      "sha256": "3353bfdfece3ff8975e8425044c60b17bc2cee5c01d02dd8200fbb2c714b89d2"
    }
  ]
}
```

Use the [build instructions](../README.md) first. Run from the repository root.
Keep the printed directory if you intend to replay the result later.

```sh
work=$(mktemp -d)
export CIVIC_STORE="$work/store"
bin/civic -store "$CIVIC_STORE" import -manifest "$CIVIC_MANIFEST" \
  -archive "$CIVIC_ARCHIVE" -month 2025-04 > "$work/snapshot.json"
CIVIC_SNAPSHOT=$(jq -er .snapshot_id "$work/snapshot.json")
export CIVIC_SNAPSHOT
jq '{snapshot_id, start:"2025-04-01T00:00:00+02:00",
     end:"2025-05-01T00:00:00+02:00", timezone:"Europe/Madrid", grain:"hour"}' \
  "$work/snapshot.json" > "$work/question.json"
bin/civic -store "$CIVIC_STORE" get_coverage < "$work/question.json" > "$work/answer.json"
jq '{evidence_id}' "$work/answer.json" | bin/civic -store "$CIVIC_STORE" get_evidence \
  > "$work/receipt.json"
jq '{snapshot_id, result_sha256, result}' "$work/receipt.json"
printf 'Local working directory %s\n' "$work"
```

## Independent comparison

Set `CIVIC_REFERENCE` to an independently computed JSON file outside the
repository. The opt-in test compares `noise_numeric` fields `Rows`, `IDs`,
`Hours` and `IDHours` and `noise_clock` fields `total`, `local_z_ids`,
`local_z_rows` and `unequal_instants`. It derives the ceiling from the
reference ID count and the elapsed interval. It never uses the reference
as input to either product executable.

```sh
CIVIC_BIN="$PWD/bin" go test -count=1 -v ./integration -run '^TestAprilReference$'
```

Without `CIVIC_REFERENCE` the test explicitly skips. With only the reference
and operator input variables set, it imports into a fresh temporary store.
With `CIVIC_STORE` and `CIVIC_SNAPSHOT` it reuses and verifies the prepared
snapshot. For network isolation, build the test executable first and run
it in an OS environment that denies network access. For example, on a Mac
with `sandbox-exec` available, use the same exported variables as above.

```sh
CGO_ENABLED=0 go test -c -trimpath -o "$work/check" ./integration
CIVIC_BIN="$PWD/bin" sandbox-exec -p '(version 1)(allow default)(deny network*)' \
  "$work/check" -test.run '^TestAprilReference$' -test.v
```

## Interpretation

The CSV has four unquoted fields in order. `Timestamp_UTC` must end in
`Z`. `Timestamp_local` must denote the same instant, either as `Z` or at
the correct Europe/Madrid offset. Timestamps have second precision.
`Id_Instal` identifies the installation. `Nivell_LAeq_1min` identifies
the expected measurement. The dB interpretation follows the field label.
The importer checks numeric presence and does not verify physical calibration,
compute equivalent sound levels or assume that a missing reading means silence.

The independent real-file comparison is a regression check on one captured
edition. Use synthetic data for routine builds. No originals or reference
files are required to run the default suite.
