package press

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type IndexUse struct {
	ID         string `json:"index_id"`
	Captures   int    `json:"captures"`
	Pages      int    `json:"pages"`
	Candidates int    `json:"candidate_pages"`
	Blocks     int    `json:"blocks_read"`
}

type selection struct {
	ids   []string
	pages map[string][]bool
	info  *IndexUse
	stale bool
}

// A phrase mask is shared by the terms of one alternative. Each required
// bit must be present on the same page. Word order is checked on the text.
type phraseMask struct {
	pages []uint32
	bits  uint32
}

func matchesPhrase(masks []phraseMask, page int) bool {
	for _, m := range masks {
		if m.pages[page] == m.bits {
			return true
		}
	}
	return false
}

// Every bit is one distinct normalized query word. For "all" and "phrase"
// this is an intersection across words, not across alternative OCR readings.
func (f filter) candidates(ctx context.Context, file *os.File, d *directory, id string, alternatives []filter) (selection, error) {
	info := &IndexUse{ID: id, Captures: len(d.Files)}
	for _, m := range d.Files {
		info.Pages += m.Pages
	}
	mask := make([]uint32, info.Pages+1)
	terms := map[string]uint32{}
	var wanted uint32
	var buckets [groups * bucketCount]bool
	for _, w := range f.words {
		if terms[w.term] != 0 {
			continue
		}
		v := uint32(1) << len(terms)
		terms[w.term] = v
		wanted |= v
		buckets[bucket(w.term)] = true
		if n := utf8.RuneCountInString(w.term); f.OCR && n >= ocrMinRunes && n <= ocrMaxRunes {
			for i := (n - 1) * bucketCount; i < (n+2)*bucketCount; i++ {
				buckets[i] = true
			}
		}
	}
	// Read each posting block at most once, even when many spellings
	// share terms. Exact alternatives must not expand the OCR vocabulary.
	var phrases []phraseMask
	extra := make(map[string][]phraseMask)
	for _, phrase := range alternatives {
		m := phraseMask{pages: make([]uint32, info.Pages+1)}
		for i, w := range phrase.words {
			bit := uint32(1) << i
			m.bits |= bit
			extra[w.term] = append(extra[w.term], phraseMask{pages: m.pages, bits: bit})
			buckets[bucket(w.term)] = true
		}
		phrases = append(phrases, m)
	}
	var offset int64
	for i, blk := range d.Blocks {
		start := offset
		offset += int64(blk.Size)
		if !buckets[i] || blk.Size == 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return selection{}, err
		}
		b := make([]byte, blk.Size)
		if _, err := file.ReadAt(b, start); err != nil || snapshot.Hash(b) != blk.SHA {
			return selection{}, brokenIndex
		}
		info.Blocks++
		if err := readPostings(ctx, b, i, mask, terms, f.OCR, extra); err != nil {
			return selection{}, err
		}
	}
	sel := selection{pages: map[string][]bool{}, info: info}
	cursor := 0
	found := false
	for _, m := range d.Files {
		cursor += m.Pages
		if f.Capture != "" && f.Capture != m.ID {
			continue
		}
		found = true
		var hits []bool
		for i, t := range mask[cursor-m.Pages+1 : cursor+1] {
			if wanted != 0 && (t == 0 || f.Mode != "any" && t != wanted) && !matchesPhrase(phrases, cursor-m.Pages+i+1) {
				continue
			}
			if hits == nil {
				sel.ids = append(sel.ids, m.ID)
				hits = make([]bool, m.Pages)
				sel.pages[m.ID] = hits
			}
			hits[i] = true
			info.Candidates++
		}
	}
	if !found {
		return selection{}, fail("capture_not_found", "newspaper capture not found")
	}
	return sel, nil
}

func readPostings(ctx context.Context, b []byte, slot int, mask []uint32, terms map[string]uint32, ocr bool, extra map[string][]phraseMask) error {
	for i := 0; len(b) > 0; i++ {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		size, n := binary.Uvarint(b)
		if n <= 0 || size > uint64(len(b)-n) {
			return brokenIndex
		}
		term := string(b[n : n+int(size)])
		b = b[n+int(size):]
		count, n := binary.Uvarint(b)
		if n <= 0 || count == 0 || count >= uint64(len(mask)) || bucket(term) != slot {
			return brokenIndex
		}
		b = b[n:]
		bits := terms[term]
		additional := extra[term]
		if ocr {
			for q, v := range terms {
				if ocrEqual(q, term) {
					bits |= v
				}
			}
		}
		doc := uint64(0)
		for range count {
			delta, n := binary.Uvarint(b)
			if n <= 0 || delta == 0 || delta >= uint64(len(mask))-doc {
				return brokenIndex
			}
			doc += delta
			mask[doc] |= bits
			for _, m := range additional {
				m.pages[doc] |= m.bits
			}
			b = b[n:]
		}
	}
	return nil
}

// A direct capture lookup is already cheaper than opening an index. An
// explicit scan bypasses the index, including when recovering from damage.
func (f filter) selectPages(ctx context.Context, root string, alternatives []filter) (selection, error) {
	scan := func(stale bool) (selection, error) {
		ids, err := captures(filepath.Join(root, folder), f.Capture, 256)
		return selection{ids: ids, stale: stale}, err
	}
	if f.Index == "scan" || f.Capture != "" && f.Index != "required" {
		return scan(false)
	}
	path := filepath.Join(root, indexFile)
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		if f.Index == "required" {
			return selection{}, fail("index_not_found", "run index_newspapers first")
		}
		return scan(false)
	}
	if err != nil || !st.Mode().IsRegular() {
		return selection{}, brokenIndex
	}
	file, err := os.Open(path)
	if err != nil {
		return selection{}, brokenIndex
	}
	defer file.Close()
	if now, err := file.Stat(); err != nil || !os.SameFile(st, now) {
		return selection{}, brokenIndex
	}
	d, id, err := readDirectory(file, st.Size())
	if err != nil {
		return selection{}, err
	}
	if fresh, err := current(ctx, root, d); err != nil {
		return selection{}, err
	} else if !fresh {
		if f.Index == "required" {
			return selection{}, staleIndex
		}
		return scan(true)
	}
	return f.candidates(ctx, file, d, id, alternatives)
}
