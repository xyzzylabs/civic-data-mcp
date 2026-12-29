# Record dataset permissions

Use this offline command to record decisions already reviewed for **one proposed paid project**. It accepts one JSON object on stdin and takes no arguments. Run from the repository root with Go 1.25 or newer.

```sh
GOPROXY=off go run -mod=readonly ./examples/usage-terms <<'JSON'
{"schema":"use_terms/v1","sources":[{"id":"a","kind":"dataset","allow":["analyze"],"deny":["redistribute"],"credit":true}]}
JSON
```

Expected stdout

```json
{"schema":"use_inputs/v1","sources":[{"id":"a","allow":["analyze"],"deny":["redistribute"],"credit":true}]}
```

Each action is independent. The six actions are `acquire`, `retain`, `analyze`, `send_model`, `deliver_aggregate` and `redistribute`. An action in neither list is **unknown** and grants no permission. In this example, sending data to a model and delivering aggregates both remain unknown. A true `credit` means attribution is required.

- Limit input to 256 KiB including whitespace and 1–64 sources with distinct IDs matching `^[a-z][a-z0-9_-]{0,47}$`.
- Every field shown is required. Only `dataset` is accepted for `kind`. Supply a boolean for `credit` and disjoint, duplicate-free arrays for `allow` and `deny`. Either or both may be empty.
- Output is compact JSON followed by LF. The command drops `kind` and sorts sources by ID and actions within each list in ascending byte order.
- Invalid input, including unknown, repeated or miscapitalized keys, exits with status 1, empty stdout and a generic message on stderr.

The caller supplies the decisions. This command does not verify authority, interpret licenses, provide legal advice or perform any action on a dataset.
