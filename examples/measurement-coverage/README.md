# Check declared measurement coverage

Compare a list of requested measures with local record declarations. The command uses only the Go standard library and takes no arguments. Run the synthetic example from the repository root with Go 1.26 or newer.

```sh
GOPROXY=off go build ./examples/measurement-coverage
echo '{"schema":"coverage_query/v1","needs":["alpha","beta"],"scope":"s","grain":"day","unit":"mm","start":1,"end":10,"records":[{"id":"a","measure":"alpha","scope":"s","grain":"day","unit":"mm","start":1,"end":10,"access":"fragment"}]}' | ./measurement-coverage
```

```json
{"schema":"measurement_coverage/v1","items":[{"measure":"alpha","hits":[{"id":"a","gaps":[]}]},{"measure":"beta","hits":[]}]}
```

## Input limits

- Send one UTF-8 JSON object on stdin, at most 262,144 bytes including whitespace. All fields shown are required, unique and case-sensitive. Invalid input, including nulls, unknown keys and trailing JSON, exits 1 with empty stdout and a generic message on stderr.
- Supply 1–64 unique measure IDs in `needs` and 0–128 records with unique record IDs. All IDs, including `measure`, `scope`, `grain` and `unit`, match `[a-z][a-z0-9_-]{0,47}`.
- Each period includes both endpoints. Use integers from 0 to 1,000,000,000 with `start <= end`. Input periods must use a common scale. The command performs no calendar or unit conversions.
- Every record must declare `access` as `fragment`, `metadata` or `denied`. All records undergo validation, including denied and unrequested records.

## Read the result

Success writes one compact JSON object followed by LF. Each requested measure has one item. Its hits include all matching records except denied ones. Items and hits are sorted by measure and record ID respectively in ascending byte order.

Each hit lists its gaps once, in this order.

1. `access` for metadata alone.
2. `scope`, `grain`, then `unit` for each unequal ID.
3. `period` if the record starts later or ends earlier than requested.

Records are checked separately. Two partial periods do not combine into one hit. Empty `gaps` means the declaration satisfies these checks. Empty `hits` means no eligible declaration was supplied. The caller supplies access labels. Declarations cannot establish row-level quality, continuity or authorization.

```sh
GOPROXY=off go test -count=1 -mod=readonly ./examples/measurement-coverage
GOPROXY=off go vet ./examples/measurement-coverage
```
