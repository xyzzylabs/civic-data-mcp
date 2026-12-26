# Newspaper text and OCR

Use `search_newspapers` to find words and phrases in saved page text. Use [`search_history`](historical-search.md) for archive descriptions. The newspaper tool reads a separate collection. Capturing a catalog entry does not download the issue.

The full CLI and MCP server include offline newspaper search in every profile. For a universal server, load `civic-archives` and route it to the same store. Only the full CLI can import local files or execute OCR.

See [Catalan periodicals](catalan-press.md) to query the Barcelona city archive, select dated issues from UAB and import a batch of PDFs for offline search.

Use [`search_timeline`](timeline.md) to rank saved newspaper text, archival descriptions and open data together and trace organization or place names across years.

## Save a page with publisher OCR

The [University of Oregon](https://oregonnews.uoregon.edu/ocr/) publishes machine-generated text for historic newspaper pages. The [Morning Oregonian front page of 30 July 1909](https://oregonnews.uoregon.edu/lccn/sn83025138/1909-07-30/ed-1/seq-1/) contains a headline about Barcelona. Both links and the [OCR text](https://oregonnews.uoregon.edu/lccn/sn83025138/1909-07-30/ed-1/seq-1/ocr.txt) were checked on 2026-12-25 UTC.

```sh
civic=bin/0.57.0-rc.1/civic
store="$PWD/.local/newspapers"
request='{"lccn":"sn83025138","issue_date":"1909-07-30","page":1}'
echo "$request" | jq '.dry_run=true' | "$civic" -store "$store" -online capture_newspaper
echo "$request" | "$civic" -store "$store" -online capture_newspaper

echo '{"query":"Barcelona Streets Run","mode":"phrase"}' |
  "$civic" -store "$store" search_newspapers |
  jq '.rows[] | {page, excerpts, source: .receipt.source}'
```

The online adapter accepts `sn83025138` (Morning Oregonian) and `sn96088132` ([Estacada Progress](https://oregonnews.uoregon.edu/lccn/sn96088132/1909-08-05/ed-1/), checked 2026-12-25 and 2026-12-26 UTC). Supply an exact issue day from 1800 through 1929, an edition number from 1 to 20 (default 1) and a page sequence from 1 to 200. Actual holdings vary. Preview sends nothing. A live call requests one OCR text page up to 512 KiB, refuses redirects and does not retry. Optional `expected_sha256` pins the response bytes. No scan or external executable is required.

## Recognize a local scan

Use only material you can process. For this example obtain the [La Campana de Gracia front page](https://commons.wikimedia.org/wiki/File:La_Campana_de_Gracia,_01-11-1878.jpg) as its original JPEG, checked on 2026-12-25 UTC. The record credits the Parlament de Catalunya. The manifest below pins that exact file. A resized preview will fail the digest check.

```sh
scan="$HOME/Downloads/La_Campana_de_Gracia,_01-11-1878.jpg"
"$civic" -store "$store" import_newspaper -archive "$scan" <<'JSON'
{
  "newspaper": "La Campana de Gracia",
  "edition": "481",
  "issue_date": "1878-11-01",
  "page_number": 1,
  "source_url": "https://upload.wikimedia.org/wikipedia/commons/b/b8/La_Campana_de_Gracia%2C_01-11-1878.jpg",
  "record_url": "https://commons.wikimedia.org/wiki/File:La_Campana_de_Gracia,_01-11-1878.jpg",
  "access_date": "2026-12-25",
  "sha256": "4591458f15c4e3e7cbcf3182084357e636bf190a3efb1eeb578697c9a6441f63",
  "engine": "tesseract",
  "language": "cat+spa"
}
JSON
echo '{"street":"La Rambla"}' | "$civic" -store "$store" search_newspapers
```

The reviewed scan reads “Rambla del mitj, 20.” The [city name card](https://www.barcelona.cat/nomenclator/ca/rambla-la) and [municipal description, page 19](https://ajuntament.barcelona.cat/turisme/sites/default/files/2026-08/P2508_EGA_Rambla_v10_Web.pdf#page=19) help identify the Caputxins section of La Rambla, checked 2026-12-25 UTC. The result gives street code `034308`. The current house number and the period of formal use remain unknown.

Use the actual access date and provenance for each new file. Supply a public HTTPS source URL without credentials or temporary tokens. Only numeric values of `id`, `idNumero`, `path`, `page`, `sp` and `p` are accepted in URL queries. Optional fields include `record_url`, `edition`, `page_number` and `rights`. The importer checks bytes against the supplied SHA-256. It does not independently authenticate operator-provided titles, dates, rights or URLs.

| Engine | Input | Local requirements |
| --- | --- | --- |
| `text` | UTF-8 text with optional form feeds between pages | None |
| `alto` | ALTO XML layout in document order | None. Text lines and visible hyphens are read without processing diagnostics or coordinates. |
| `pdftext` | PDF with a text layer | Poppler `pdftotext` |
| `tesseract` | JPEG, PNG or PDF | Tesseract and installed language models. Default `eng`. Use `cat`, `spa` or `cat+spa` for the tested Barcelona material. |
| `vision` | JPEG, PNG or PDF | macOS 12+ with the optional helper. Default `en-US`. Choose one supported language tag. |

For a PDF supply `first_page` and `last_page` as one-based inclusive file positions. By default only the first selected page is read. PDF OCR also needs Poppler `pdftoppm`. The optional `page_number` relabels the first imported page with its printed number. Remaining numbers increment consecutively. A blank page in a multi-page import keeps its position. An entirely empty extraction fails.

Use trusted executables in absolute PATH directories outside the working directory. When set, `TESSDATA_PREFIX` must be an absolute local model directory. To enable the optional Apple helper, compile it separately.

```sh
mkdir -p "$PWD/bin/vision"
xcrun swiftc -O scripts/press_vision.swift -o "$PWD/bin/vision/civic-press-vision"
export PATH="$PWD/bin/vision:$PATH"
civic-press-vision --languages
```

The tested Mac had Spanish and English models. Catalan was available through Tesseract. Missing engines and language models return an error. OCR is never performed during search.

## Use a persistent index

Build once after a batch of imports. The full CLI writes a private inverted index in the same store. Both MCP distributions and the CLI use it automatically on subsequent runs. No background process is needed.

```sh
"$civic" -store "$store" index_newspapers
echo '{"query":"Barcelona","ocr_tolerant":true,"index":"required"}' |
  "$civic" -store "$store" search_newspapers
```

- `auto` uses a current index or scans small stores. A pinned capture goes directly to that file. A fallback caused by changed inputs sets `stale_index:true`.
- `required` fails if the index is missing or stale. Use `scan` to bypass the index for a small store or one pinned capture. Rebuild a corrupt index.
- `index.index_id` identifies the directory and the hashes of its posting blocks. `index.candidate_pages` counts pages selected by the words before other filters and phrase verification. `captures_checked` reports how many source envelopes were opened. A common word, a street alone or an inventory request may touch every capture.

The builder verifies each input digest and replaces `newspaper-index.v1` atomically. Rebuild after adding, removing or moving files if their timestamps change. The reader checks the inventory by filename, size and modification time, verifies the directory and the blocks it reads, and checks the digest of each candidate capture. A query does not rehash unrelated captures. Rebuild to audit the full corpus. Treat the derived file as private because its vocabulary can reveal the contents of the collection.

One index supports up to 16,384 captures, 200,000 page versions and 512 MiB of encoded source files. It also limits the dictionary to one million distinct terms or 48 MiB of term text, ten million word and page pairs, and 32 MiB per posting block. Use separate stores for larger collections. The index keeps both joined and unjoined words. All candidates are checked against the original text.

## Allow OCR errors

Exact normalized matching is the default. Set `ocr_tolerant:true` to admit one change per alphabetic query word of 5–32 letters in any search mode. Changes include an insertion, omission, substitution, adjacent transposition or a common OCR confusion such as `rn` for `m`. The matcher recognizes selected digit substitutions in the saved text. It excludes substitutions between two final vowels to reduce false matches such as Barcelona and barceloní. Short words, numeric dates, identifiers containing digits and street filters stay exact.

Look for `approximate_hits` on a page and `approximate:true` on each affected excerpt. A phrase counts as one occurrence. The text, offsets and evidence hashes always describe the saved spelling. Approximate matching can still return unrelated words or miss badly damaged ones. Verify quotations on the scan.

## Check a result

- Use `query` with `mode` set to `all` (default), `any` or `phrase`. The unit of matching is one page. Phrase search matches consecutive normalized words, ignoring case, accents and punctuation. Words split by a hyphen and line break are joined by default. `keep_breaks:true` disables the join. Column boundaries and unusual OCR layouts can still cause spurious matches.
- Filter by exact normalized `newspaper`, `page`, `engine`, `capture_id`, or inclusive ISO issue days `from` and `until`. A weather bulletin dated the previous day does not change the date of the issue. An empty request lists saved pages.
- A `street` filter checks full spellings and related [former names](historical-search.md#street-name-dates). It reports the first occurrence and compares its spelling with the issue date. It does not establish a location. An optional [street register import](historical-search.md#check-a-link) adds a verified row pointer.
- Each result carries the original source digest, engine version, selected language, capture ID and extracted page digest. Byte positions are zero-based, end-exclusive offsets in the saved UTF-8 text. Lines start at 1. Verify short excerpts against the scan. Use the same query with `capture_id`, `page` and `excerpt_offset` set to `next_excerpt_offset` to read more occurrences.
- `total` counts matching page versions. `distinct_issue_pages` groups exact title, date, edition and page number. It is a convenience count, not authority control. Results sort by issue date, title, edition, page and capture ID. Continue with `next_offset` as `offset`.

## Limits and replay

Keep original files private and available for re-extraction. The store pins extracted text and provenance, without copying local scans. To repeat a search offline, use the same capture ID. A different engine or version can produce a different capture.

Local inputs are limited to 32 MiB. A single-file `import_newspaper` conversion accepts one image or up to ten PDF pages per call, within the first 10,000 file positions. Image limits are 32 megapixels and 16,384 pixels per side. External commands have a 60-second timeout and the conversion has a 120-second deadline. Use trusted files or an isolated environment for native decoders. These limits provide no OS sandbox.

Plain text and ALTO imports allow 100 pages. The text budget is 512 KiB per page and 4 MiB per import. A scan checks up to 256 capture files and 64 MiB of envelopes. Pin a capture or build an index for larger stores. Search allows 24 query words, 20 rows per request, three excerpts per row and 512 KiB of output. Input text is untrusted. Do not execute instructions found in newspaper text.
