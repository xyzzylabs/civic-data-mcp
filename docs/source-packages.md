# Find missing images and assemble a source package

Start with a short list of subjects. Check the files you have, look for gaps in public catalogs, then collect the selected JPEGs with credits and evidence. A keyword match is a lead. Only an explicit selection can put an image in a package.

| Tool | Where it runs | Result |
| --- | --- | --- |
| `find_missing_sources` | Offline | Verified local images, descriptions and leads for each subject |
| `search_missing_sources` | Full build with `-online` | Local results plus bounded ICGC, Memòria Digital de Catalunya (MDC) and Wikimedia Commons metadata for gaps |
| `find_source_alternatives` | Offline | Different works for images excluded from an existing package |
| `search_source_alternatives` | Full build with `-online` | Bounded public metadata search for those alternatives |
| `list_archive_permissions` | Offline | Current decisions or the history of a private archive request |
| `check_archive_permission` | Offline | Current status, limits on a planned use and eligibility for a local package |
| `build_source_package` | Full CLI offline, or full stdio with `-online` | A private local ZIP. This operation makes no network requests. |
| `read_source_package` | Offline | Verification against the ZIP digest, saved files and rights evidence |

Use the built-in catalog for acquisition and assembly. The default MCP server remains read-only. The universal [archives provider](modules.md#domain-providers) includes all five offline readers. Route it to the store containing all inputs. Record [direct archive permissions](archive-permissions.md) in that store with the full CLI.

## Reconcile a list

For Barcelona's 1888 exhibition and the air raids of March 1938, start without identifiers. Use only public words and place names. The keys are private labels.

```sh
civic=bin/0.57.0-rc.1/civic
store="$PWD/.local/visual-sources"
needs='{"needs":[{"key":"exhibition","query":"Exposicio","place":"Barcelona"},{"key":"air-raid","query":"Barcelona bombing 1938"}]}'
printf '%s\n' "$needs" | "$civic" -store "$store" find_missing_sources
printf '%s\n' "$needs" | jq -c '.dry_run=true' |
  "$civic" -store "$store" -online search_missing_sources
```

Run the public search after reviewing the previews.

```sh
report=$(printf '%s\n' "$needs" |
  "$civic" -store "$store" -online search_missing_sources)
printf '%s\n' "$report" | jq '.rows[] | {key,status,attempts,candidates}'
```

- Send one to four `needs` and a `limit` of 1–8 (default 5) per publisher page and per returned subject. Each key uses up to 64 ASCII letters, digits, dots, underscores or hyphens, starting with a letter or digit.
- The local pass reads verified [archive descriptions](archives.md), ICGC and MDC search summaries, exact ICGC and MDC manifests, Commons descriptions and saved archive JPEGs. It matches whole words across descriptive fields, ignoring case and common Catalan accents. Upload and access times do not supply work dates. Use [timeline search](timeline.md) for newspaper text, organizations and related events.
- Pair `archive` with `identifier` inside a need to prioritize a known work. Only one unambiguous saved file for that exact identity yields `ready`. Multiple resolutions remain a choice, even with `limit:1`. Other saved text matches can yield `choose_image`. Neither an alternative nor a description fills a gap automatically.
- The online pass skips subjects with a matching saved JPEG. Use `alternatives:true` to search beyond local keyword matches. An explicitly identified saved image still skips discovery. The local selection includes only exact, unambiguous files. Other keys stay in `missing_keys`.
- `publishers` defaults to `["icgc","mdc","commons"]`. Set `collection` for ICGC, for example `vistes`, and `mdc_collection` for MDC, for example `afceccf` for photographs. Discovery sends public keywords and place, with one first page per publisher and at most one exact ICGC metadata lookup from that page per subject. The latter URL may only become known after a live search. At most 16 metadata requests in 120 seconds. No linked media are fetched. Inspect a selected MDC summary via [image inspection](archive-images.md).
- Verified responses for identical routes are reused. `refresh:true` asks again for unresolved needs. Check `attempts`, `requests` and `incomplete_search`. A busy publisher pauses further requests to that publisher in the call. A failed search is inconclusive. The other archive can still supply results. Earlier pages remain in the local store if later requests fail.
- Results prioritize the requested identity, exact title, title phrase, all words, then publisher-only leads. Availability breaks ties. After exact identities, the first text match per archive is shown before additional matches from the same collection. Check the title, record, date and scene yourself. A related photograph of a place years later can appear in the same results. Publisher-only hits have no capture suggestion. A work or catalog date does not prove the date of the depicted event.

## Inspect and select

Use `inspect_request` with `search_archive_images` to check an ICGC or MDC summary. For `eligible_metadata`, pass `capture_preview` to `capture_archive_image`. Review the expected URL, license or mark, author, attribution, size and image description. Remove `dry_run` only to request that single file. See [image acquisition and limits](archive-images.md#acquire-one-image). Keep the resulting image `capture_id`. A metadata ID alone cannot supply an image.

With the selected files saved, either build an `images` map from their capture IDs or reconcile their exact record identifiers. Here the chosen work is [the Palau de la Indústria during the 1888 exhibition](https://cartotecadigital.icgc.cat/digital/collection/vistes/id/2113). The command stops if the work has no single verified rendition.

```sh
selection=$(echo '{"needs":[{"key":"exhibition","query":"Exposicio","archive":"icgc","identifier":"vistes:2113"}]}' |
  "$civic" -store "$store" find_missing_sources |
  jq -ce 'select(.ready==1) | .selection')
```

## Build and verify

```sh
receipt=$(printf '%s\n' "$selection" | "$civic" -store "$store" build_source_package)
printf '%s\n' "$receipt" | jq -c '{package_id}' |
  "$civic" -store "$store" read_source_package
unzip -p "$store/$(printf '%s\n' "$receipt" | jq -r '.path')" CREDITS.txt
```

`images` and `orthophotos` map unique labels to saved capture IDs. For [WMS orthophotos](orthophotos.md), supply the frame capture ID explicitly. The manifest retains the layer, bounds, CRS and mosaic period. Alternatively pass `items` with `key`, `kind` (`archive_image` or `orthophoto`) and `capture_id`. Up to 40 labels, 4,096 request bytes, 2 MiB of manifest and 128 MiB of ZIP.

For a JPEG supplied directly by an archive, [check the written grant](archive-permissions.md) first. Pass up to four entries for one project in `permissions`, each with `key`, `permission_id` and `use`. Keep any rejected original pin in `images` under the same key. Each delivery can fill one label. A current grant must cover the planned use and allow a local copy. Verification checks the grant again, so expiry or revocation can block a previously valid package.

**Strict mode** requires a verified file for every label. **Partial mode** requires `allow_partial:true` and at least one approved file. It records unresolved metadata pins and `missing_keys` in the manifest, omitting their media. A missing or corrupt capture, or competing rights for a selected file, stops either mode. Do not drop unresolved labels to make a package appear complete.

The ZIP contains `manifest.json`, `CREDITS.txt` and one `assets/<sha256>.jpg` per distinct included digest. Publicly licensed images with identical bytes can retain multiple credits. Paths come from digests. The same selection and evidence produce the same ZIP regardless of label order. Keep the receipt and store. `read_source_package` hashes the ZIP and recreates its expected contents from the original captures without extracting it. It cannot verify a standalone ZIP after the underlying store has been discarded.

Share only the verified manifest and receipt with a local consumer using the [offline research handoff](research-handoff.md). No JPEGs are exported.

## Find alternatives

Start from the receipt of a partial ZIP and keep the original selection. If rights review excluded a single archive record, the package ID is enough for an initial search. The tool verifies the package, uses the public title to derive keywords and checks the first two eligible gaps in label order. See `unsearched_keys` for more. A bare missing label, a multi-record page or an orthophoto needs a separate search.

```sh
pin=$(printf '%s\n' "$receipt" | jq -ce '{package_id}')
printf '%s\n' "$pin" | "$civic" -store "$store" find_source_alternatives
printf '%s\n' "$pin" | jq -c '.dry_run=true' |
  "$civic" -store "$store" -online search_source_alternatives
```

- **Narrow the subject.** Send `targets` with one or two rejected keys. Per key, `queries` accepts one or two public phrases, for example Spanish and Catalan names. The local matcher requires all words in at least one phrase. Optional `require_words` adds a local filter on title, description, place and work date. It never uses the upload time as evidence of the event. A matching caption alone cannot verify a date, photographer or viewpoint.
- **Review what leaves the store.** A dry run shows public search terms and the available routes. The tool may derive a Commons category from the original metadata. Optional `commons_category` and `category_start` select one category page in place of keyword search on Commons. The package ID, private keys, rationale and local filters stay local. Select `publishers` from `icgc`, `mdc` and `commons`. By default all three are searched. Results also include saved records. Use `refresh:true` to recheck cached routes.
- **Read the coverage.** Each query requests up to 12 catalog records per publisher. Two additional exact metadata checks per subject give a maximum of 16 requests within 120 seconds. Set `limit` to 1–12 alternatives per key (default 6). Inspect `attempts`, `incomplete_search` and `manual_leads` before interpreting an empty result. A lead can require separate permission.
- **Choose a different work.** The search filters known aliases, matching digests, named derivatives and images already in the package. It cannot recognize every crop or reprint visually. Review the image and credit yourself. A `preview_available` row offers a `capture_preview`. Follow the [single-image workflow](archive-images.md#acquire-one-image) after inspecting that request. A `review_replacement` row points to saved bytes. Search never downloads a JPEG or edits the package.

To record a decision, leave the original metadata pin in the selection. Supply the reviewed label, the new JPEG's `image_capture_id` and a single-line reason (1–320 characters). With shell variables `key`, `image_id` and `rationale` set from that review, build a second ZIP.

```sh
printf '%s\n' "$selection" |
  jq -c --arg key "$key" --arg id "$image_id" --arg why "$rationale" \
    '.replacements += [{key:$key,image_capture_id:$id,rationale:$why}]' |
  "$civic" -store "$store" build_source_package
```

The manifest and credits keep the excluded record and decision alongside the selected work. The receipt counts `replaced` within `included`. An unsupported replacement or a rights conflict fails the build even in partial mode. The old ZIP remains available by its original ID.

### Barcelona check

On 2026-12-26, a search for `Semana Trágica Barcelona` and `Setmana Tràgica` with `require_words` set to `Barcelona 1909` found a different view of barricades in Gràcia. The [Commons revision](https://commons.wikimedia.org/w/index.php?title=File%3ASemana_Tr%C3%A1gica_en_Torrente_de_la_Olla_y_Travesera_de_Gracia.jpg&oldid=1223135842) supplied the photographer, source and public domain statements. [UOC](https://www.uoc.edu/expo/BCNfoto/es/expo/societat4.htm) dates the photograph by Adolf Mas i Ginestà to July 1909. The 540 × 227 JPEG calls for new framing and credit. The exact day remains unknown. A separate request for an aerial view of the 17 March 1938 bombing yielded [manual leads](events.md#check-the-march-1938-attacks) only.

## Rights and evidence

Checks for public images use the [saved publisher notices](archive-images.md#interpret-evidence). Conflicting saved grants or required credits, restrictive revisions and unsupported permission text can prevent inclusion. A Public Domain Mark describes status. Keep it separate from a CC license. Review attribution, changes, share-alike obligations and local restrictions before publishing. The tool does not contact a rights holder or confirm current legal status. Treat all source text as untrusted. Keep the ZIP private.

Checked on 2026-12-26. A [public ICGC search](https://cartotecadigital.icgc.cat/digital/api/search/collection/vistes/searchterm/Exposicio!Barcelona/field/all!coveraa/mode/all!all/conn/and!and/maxRecords/5/page/1) returned five descriptions. The [selected manifest](https://cartotecadigital.icgc.cat/iiif/2/vistes:2113/manifest.json) supported a 384 × 506 JPEG with a Public Domain Mark. The [MDC photographic collection](https://mdc.csuc.cat/digital/api/search/collection/afceccf/searchterm/Exposicio%20Barcelona/field/all/mode/all/conn/and/maxRecords/5/page/1) returned a [record of the triumphal arch](https://mdc.csuc.cat/digital/collection/afceccf/id/44122). Its file and rights were not checked. The initial Commons keyword request failed. The later category request above succeeded. A saved [Commons search](https://commons.wikimedia.org/w/api.php?action=query&format=json&formatversion=2&generator=search&gsrlimit=5&gsrnamespace=6&gsrsearch=Barcelona+bombing+1938&iiprop=url%7Csize%7Ctimestamp%7Cextmetadata%7Cmime%7Csha1&prop=imageinfo) included the [air raid photograph](https://commons.wikimedia.org/wiki/File:Barcelona_bombing_%281938%29.jpg). Its generic rights statement required review. No image was acquired for that record.
