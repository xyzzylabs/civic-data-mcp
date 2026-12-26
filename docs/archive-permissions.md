# Direct archive permissions

Use a private case when a collection supplies written terms for a specific photograph and production. Keep the public description and the correspondence separate. Nothing in Civic contacts the archive, submits a form, pays a fee, validates a signature or publishes a file.

## Record correspondence

Use the full CLI offline. Use the same private store as the [source package](source-packages.md). Keep documents and operator JSON outside Git. Store only the minimum information required. The server exposes case metadata and grant conditions to clients with access to this store. Keep private contacts out of those fields.

```sh
civic=bin/0.57.0-rc.1/civic
"$civic" -store "$store" record_archive_permission -document "$document" < "$decision"
```

Prepare `decision` as a JSON object with the following fields. Compute each SHA-256 from the exact file bytes and use lowercase hex. The command checks each pin before saving a private copy.

| Field | Value |
| --- | --- |
| `case_id`, `key` | Stable case identifier and package label, each starting with an ASCII letter or digit. Letters, digits, dot, underscore and hyphen are allowed, up to 64 characters. |
| `archive`, `project` | Exact archive and production names. |
| `references` | One to sixteen distinct inventory references under consideration. A grant selects exactly one. |
| `original_capture_id` | Optional metadata pin for a single rejected description. Keep the original label. This links the case to `find_source_alternatives`. |
| `status` | `draft`, `submitted`, `granted`, `denied` or `revoked`. Only use `granted` for a reviewed written response. |
| `document_date`, `document_sha256` | Date of the document in YYYY-MM-DD format through today UTC, plus its file digest. Use separate evidence for submission and response. |
| `previous_id` | Omit for a new case. For a revision, use the latest `permission_id`. Preserve archive, project, label, references and original pin. |
| `grant`, `image_sha256` | Only for a grant. Supply the digest when registering a delivered JPEG. |

Keep edits as new revisions. Only the latest revision of a case can qualify. Resubmitting the current record is idempotent. One evidence document belongs to one case and decision status. The ledger cannot model one letter granting several independent images. A draft cannot be reclassified as a grant with the same document. A later JPEG can be attached to a grant with the same letter, date and unchanged terms. A replacement decision or withdrawal needs new evidence.

## Review a grant

Set the following fields in `grant` only after checking the issuer, exact file, terms and any additional rights. If a necessary term is unknown, keep the case unresolved. Never infer worldwide, commercial, editing or perpetual rights from silence.

| Field | Required information |
| --- | --- |
| `reference`, `title`, `credit`, `conditions` | Selected inventory reference, work title, credit line and relevant conditions. Keep these single-line and safe for a manifest. Check all remaining free-text conditions manually. |
| `channels` | Array chosen from `online`, `screening`, `broadcast`, `print`, `exhibition`, `internal`. |
| `territories` | Array of uppercase two-letter country codes or `worldwide`. Country codes are checked for shape only. |
| `commercial` | `commercial`, `noncommercial` or `both`. |
| `edits` | Array chosen from `unchanged`, `crop`, `pan_zoom`, `overlay`, `color`, `resize`. |
| `max_appearances` | Positive limit for this project, up to 10,000. |
| `valid_from`, `valid_until` | Inclusive dates in YYYY-MM-DD. An explicitly unlimited end date can use `perpetual`. |
| `operator_verified`, `local_package_allowed` | Operator confirmation must be true. Enter an explicit boolean for permission to copy into the local ZIP. A grant can be recorded without that permission or without an image. |

When the archive delivers a permitted JPEG, supply `image_sha256` and include `-image` in the import.

```sh
"$civic" -store "$store" record_archive_permission \
  -document "$letter" -image "$jpeg" < "$decision"
```

A record alone does not establish a match. Both offline MCP distributions support the following reads. Enable the `archives` provider on the universal host.

```sh
jq -nc --arg id "$case_id" '{case_id:$id,history:true}' |
  "$civic" -store "$store" list_archive_permissions
jq -nc --arg id "$permission_id" --slurpfile u "$use_file" \
  '{permission_id:$id,use:$u[0]}' | "$civic" -store "$store" check_archive_permission
```

The use file must contain one object with `project`, `channel`, `territory`, `commercial`, `edits`, `appearances` and `release_on`. Declare one channel and territory, either commercial or noncommercial, all planned edits or `unchanged` alone, the total appearances and the planned use date. Review each other use separately. The ledger checks the declared count, without counting exports or monitoring distribution.

Without `use`, a check only reports the decision. Inspect `effective_status`, `scope_matches`, `packageable` and `reasons`. The grant must cover today UTC and the planned date. Superseded, expired or future grants cannot pass. A matching use still needs an authorized local copy and the delivered file.

## Package and recheck

Add `permissions` to the [package request](source-packages.md#build-and-verify). Each entry contains `key`, `permission_id` and the checked `use` object. Keep any original rejected pin under the same key in `images`. Never combine a replacement and a grant for one key. Up to four direct selections for one project fit within the overall 4,096-byte request limit when compact enough. A scope failure stops even a partial build.

The ZIP records the selected terms, credit, planned use and evidence digests. The correspondence stays in the store. A later revocation blocks a fresh check and package replay. It cannot recall existing exports. Recheck before any new use. Never treat a completed package or a [handoff receipt](research-handoff.md) as approval for publication.

## Storage limits

The CLI reads up to 8,192 bytes of JSON, a regular evidence file up to 8 MiB and optionally a JPEG up to 16 MiB, 24 megapixels and 12,000 pixels per side. The private `archive-permissions` directory holds a checksummed ledger, opaque documents and supplied JPEGs. Limits are 512 revisions, 4 MiB of index and 128 MiB of distinct documents. Protect the whole store and its backups. The ledger detects mismatched bytes. It cannot detect a complete rollback by someone who controls the store or establish that a document is authentic.
