# Payload checks

`Check(data, kind, complete, required)` examines bytes in memory. The caller
must distinguish a saved sample from a whole publisher resource and verify
the snapshot digest separately. Supply `complete=true` only for a complete
file or a self-contained sample, never for a byte range.

| Level | Meaning |
| --- | --- |
| `prefix` | `prefix_only` means a signature matched. `insufficient_prefix` means more bytes may be needed. Both leave `valid` false. |
| `records` | The supplied CSV or station file passed the record checks below. |
| `structure` | The PDF or ZIP passed limited structural checks. |
| `rejected` | The first failing check returned a reason code, such as `error_response`, `missing_columns`, `invalid_csv_record` or `zip_integrity`. |

Inputs are capped at 8,192 bytes for a prefix and 16 MiB for a complete
payload. A leading markup or JSON token and common error banners trigger
review even when the declared signature might otherwise match. These
heuristics can miss other error pages or reject unusual valid data.

- CSV requires UTF-8, an optional leading BOM, a single unambiguous comma,
  semicolon or tab dialect, 2–64 unique nonblank headers of up to 256 bytes
  each without controls, and 1–100,000 equal-width records. Blank records
  fail. Quoted newlines are supported. Only CSV accepts `required`, a list
  of unique exact column names.
- Station files require 1–100,000 printable ASCII records separated by LF
  or CRLF. Each begins with 11 uppercase letters or digits, four digits,
  month 01–12 and four uppercase letters or digits. Suffixes are opaque.
- PDF checks the 1.0–1.7 or 2.0 header, final `startxref` and EOF sequence
  within the last 4 KiB, and markers at the referenced offset. It does
  not parse the object graph, render pages or assess document safety.
- ZIP accepts conventional single-disk store/deflate archives with up to
  128 entries, a directory up to 256 KiB and member paths up to 512 bytes.
  It checks path conflicts, rejects nonregular files and encrypted members,
  and streams each file to verify size and CRC. Empty directories are
  allowed. At least one file must contain data. Expansion limits are
  16 MiB per file and 64 MiB total per archive. Member contents are never
  extracted or recursively validated.

A successful check gives no assurance of origin, license, currency, coverage
or semantic correctness. Reports contain no input bytes, URLs or filenames.
