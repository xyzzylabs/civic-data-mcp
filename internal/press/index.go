package press

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// The index is derived and private. A complete replacement is published with
// one rename. A reader keeps its file descriptor even if a rebuild finishes.
const (
	indexFile   = "newspaper-index.v1"
	indexFormat = "newspaper-postings/v1"
	indexFiles  = 16384
	indexPages  = 200000
	indexInput  = 512 << 20
	maxBlock    = 32 << 20
	maxHeader   = 4 << 20
	bucketCount = 8
	groups      = ocrMaxRunes + 3 // clipped rune counts 0..34
	trailer     = 64 + 4
)

type IndexReport struct {
	ID       string `json:"index_id"`
	Captures int    `json:"captures"`
	Pages    int    `json:"pages"`
	Terms    int    `json:"terms"`
	Postings int    `json:"postings"`
	Bytes    int    `json:"index_bytes"`
}
type fileMark struct {
	ID       string `json:"id"`
	Size     int64  `json:"size"`
	Modified int64  `json:"mtime_ns"`
	Pages    int    `json:"pages"`
}
type block struct {
	Size int    `json:"size"`
	SHA  string `json:"sha256"`
}
type directory struct {
	Format string                      `json:"format"`
	Files  []fileMark                  `json:"files"`
	Blocks [groups * bucketCount]block `json:"blocks"`
}

// Bucket within each word length. Exact queries read only the buckets of
// their terms. Approximate queries expand across neighboring lengths.
func bucket(s string) int {
	var h uint32
	for i := 0; i < len(s); i++ {
		h = h*31 + uint32(s[i])
	}
	return min(utf8.RuneCountInString(s), groups-1)*bucketCount + int(h%bucketCount)
}

func inventory(ctx context.Context, root string) ([]fileMark, error) {
	dir := filepath.Join(root, folder)
	ids, err := captures(dir, "", indexFiles)
	if err != nil {
		return nil, err
	}
	marks := make([]fileMark, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		st, err := os.Lstat(filepath.Join(dir, id+".json"))
		if err != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > maxFile {
			return nil, fail("store_error", "invalid newspaper file in index inventory")
		}
		marks = append(marks, fileMark{ID: id, Size: st.Size(), Modified: st.ModTime().UnixNano()})
	}
	return marks, nil
}

func current(ctx context.Context, root string, d *directory) (bool, error) {
	marks, err := inventory(ctx, root)
	if err != nil || len(marks) != len(d.Files) {
		return false, err
	}
	for i, m := range marks {
		m.Pages = d.Files[i].Pages
		if m != d.Files[i] {
			return false, nil
		}
	}
	return true, nil
}

var staleIndex = fail("stale_index", "newspaper editions changed, run index_newspapers again")
var brokenIndex = fail("invalid_index", "invalid newspaper index, run index_newspapers to rebuild it")

// BuildIndex verifies every input. Both raw and dehyphenated postings are
// candidates only. Rechecking the original page preserves phrase order,
// original offsets and the exact behavior of the keep_breaks option.
func BuildIndex(ctx context.Context, root string) (IndexReport, error) {
	var zero IndexReport
	files, err := inventory(ctx, root)
	if err != nil {
		return zero, err
	}
	if len(files) == 0 {
		return zero, fail("capture_not_found", "import newspaper text before indexing")
	}
	d := directory{Format: indexFormat, Files: files}
	report := IndexReport{Captures: len(files)}
	ids := make([]string, len(files))
	for i, f := range files {
		ids[i] = f.ID
	}
	postings := map[string][]uint32{}
	keys := [groups * bucketCount][]string{}
	termBytes := 0
	cursor := 0
	err = walkFiles(ctx, root, ids, indexInput, func(_ Receipt, pages []Page) error {
		d.Files[cursor].Pages = len(pages)
		cursor++
		for _, p := range pages {
			if err := ctx.Err(); err != nil {
				return err
			}
			report.Pages++
			if report.Pages > indexPages {
				return budget("index exceeds 200000 pages")
			}
			id := uint32(report.Pages)
			for _, join := range []bool{false, true} {
				if join && !strings.ContainsAny(p.Text, "-‐‑\u00ad") {
					continue
				}
				for _, w := range tokenize(p.Text, join) {
					docs := postings[w.term]
					if len(docs) == 0 {
						report.Terms++
						termBytes += len(w.term)
						if report.Terms > 1000000 || termBytes > 48<<20 {
							return budget("newspaper dictionary exceeds 1 million terms or 48 MiB")
						}
						w.term = strings.Clone(w.term)
						n := bucket(w.term)
						keys[n] = append(keys[n], w.term)
					} else if docs[len(docs)-1] == id {
						continue
					}
					report.Postings++
					if report.Postings > 10000000 {
						return budget("newspaper index exceeds 10 million postings")
					}
					postings[w.term] = append(docs, id)
				}
			}
		}
		return nil
	})
	if err != nil {
		return zero, err
	}
	problem := fail("store_error", "cannot publish newspaper index")
	dest := filepath.Join(root, indexFile)
	if st, err := os.Lstat(dest); !os.IsNotExist(err) && (err != nil || !st.Mode().IsRegular()) {
		return zero, problem
	}
	file, err := os.CreateTemp(root, ".press-index-")
	if err != nil {
		return zero, problem
	}
	defer os.Remove(file.Name())
	defer file.Close()
	for i, words := range keys {
		if len(words) == 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		slices.Sort(words)
		var buf []byte
		for _, word := range words {
			buf = binary.AppendUvarint(buf, uint64(len(word)))
			buf = append(buf, word...)
			buf = binary.AppendUvarint(buf, uint64(len(postings[word])))
			var last uint32
			for _, id := range postings[word] {
				buf = binary.AppendUvarint(buf, uint64(id-last))
				last = id
			}
			if len(buf) > maxBlock {
				return zero, budget("newspaper index block exceeds 32 MiB")
			}
		}
		if _, err := file.Write(buf); err != nil {
			return zero, problem
		}
		report.Bytes += len(buf)
		d.Blocks[i] = block{Size: len(buf), SHA: snapshot.Hash(buf)}
	}
	header, err := json.Marshal(d)
	if err != nil || len(header) > maxHeader {
		return zero, budget("newspaper index directory exceeds 4 MiB")
	}
	report.ID = snapshot.Hash(header)
	report.Bytes += len(header) + trailer
	footer := binary.LittleEndian.AppendUint32(append(header, report.ID...), uint32(len(header)))
	if _, err := file.Write(footer); err != nil || file.Sync() != nil || file.Close() != nil {
		return zero, problem
	}
	if ok, err := current(ctx, root, &d); err != nil {
		return zero, err
	} else if !ok {
		return zero, staleIndex
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if os.Rename(file.Name(), dest) != nil {
		return zero, problem
	}
	return report, nil
}

func readDirectory(f *os.File, size int64) (*directory, string, error) {
	var tail [trailer]byte
	if size < trailer || size > indexInput {
		return nil, "", brokenIndex
	}
	if _, err := f.ReadAt(tail[:], size-trailer); err != nil {
		return nil, "", brokenIndex
	}
	n := binary.LittleEndian.Uint32(tail[64:])
	start := size - trailer - int64(n)
	if n == 0 || n > maxHeader || start < 0 {
		return nil, "", brokenIndex
	}
	id := string(tail[:64])
	b := make([]byte, n)
	var d directory
	if _, err := f.ReadAt(b, start); err != nil || snapshot.Hash(b) != id || json.Unmarshal(b, &d) != nil || d.Format != indexFormat || len(d.Files) == 0 || len(d.Files) > indexFiles {
		return nil, "", brokenIndex
	}
	var total int64
	for _, blk := range d.Blocks {
		if blk.Size < 0 || blk.Size > maxBlock || blk.Size > 0 && !snapshot.DigestPattern.MatchString(blk.SHA) || blk.Size == 0 && blk.SHA != "" {
			return nil, "", brokenIndex
		}
		total += int64(blk.Size)
	}
	if start != total {
		return nil, "", brokenIndex
	}
	count := 0
	for i, m := range d.Files {
		if m.Pages < 1 || m.Pages > 100 || !snapshot.DigestPattern.MatchString(m.ID) || i > 0 && m.ID <= d.Files[i-1].ID {
			return nil, "", brokenIndex
		}
		count += m.Pages
	}
	if count > indexPages {
		return nil, "", brokenIndex
	}
	return &d, id, nil
}
