# Annual CSV projections

Use `Project` for the comma-only input accepted by the [annual panel CLI](../../examples/annual-panel/README.md). For a complete publisher CSV already accepted by `payloadcheck.Check`, use `ProjectValidated`. It reads a leading UTF-8 BOM and comma, semicolon or tab delimiters. For long tables both functions require exact selectors for year, group, metric and value. For a wide table, omit both metric and value in `ProjectValidated` and put exact count column names in `Select`. The checked path still enforces the annual limits.

Each observed year and group appears once. Arrays follow `Selection.Select`. Keep that selection with the source digest when passing a panel to another component.

| Observed cell | Value | Record | Evidence |
| --- | --- | --- | --- |
| Count of zero | `0` | Positive | Record locator |
| Reported empty | `null` | Positive | Record locator |
| Missing metric | `null` | `0` | `null` |

`SourceSHA256` covers the entire original CSV. A locator identifies a one-based logical data record after the header, its value column and the SHA-256 of `csvText[start:end]`. Offsets count raw UTF-8 bytes from zero, including any BOM in the file. The interval omits only the record's final LF or CRLF. Embedded line breaks and original quoting remain part of the digest. The digest covers the whole record, including other columns.

Wide tables use `Counts`, `Notes` and `Locations` with a unique year and group. Join those results only for the same source bytes and selectors. Long tables add the metric to the key. Unselected metric values remain opaque and their ordinals appear in `Ignored`.

Limits are 256 KiB of UTF-8 CSV, 64 columns, 1–5,000 data records and 1–16 selected metrics. Bind selector lengths and page output when serializing repeated locators. A digest identifies bytes. Neither a matching digest nor a projected cell establishes publisher identity, completeness or permission.

Run `go test -count=1 -mod=readonly ./internal/annualtable ./examples/annual-...` from the repository root. [ExampleProject](panel_test.go) demonstrates retrieval of the original record bytes.
