package portaljoin

import (
	"bufio"
	"cmp"
	"container/heap"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"sort"
)

// A disk index lives for a single call. Right keys are externally sorted
// with source offset as a tiebreaker. Index pages map the full encoded key
// to a contiguous range in a fixed-width postings file. Projection bytes
// are separate so a count or deep page need not deserialize skipped rows.
const (
	diskBudget      int64 = 4 << 30
	diskRunBytes          = 16 << 20
	diskMaxRuns           = 256
	diskPageKeys          = 128
	diskPageBytes         = 16 << 10
	diskKeyLimit          = 2200 // four 512-byte match keys, bucket, municipal code, grid and separators
	diskPostingSize       = 29
)

type diskIndex struct {
	stats                    *Stats
	runs, keys, rows, values *os.File
	chunks                   []*diskRun
	batch                    []diskEntry
	batchBytes               int
	runWriter, valueWriter   *bufio.Writer
	runPos, valuePos         int64
	directory                []diskAnchor
	indexed                  int
	pageCache                [256]diskPage
	rowCache                 [512]diskBlock
}

func diskError() error {
	return fail("store_error", "temporary disk index unavailable, full or unreadable")
}

// Every temporary byte, including intermediate sorted runs, is charged
// before writing. No caller-supplied path reaches temporary storage.
type diskWriter struct {
	file  *os.File
	stats *Stats
}

func (w diskWriter) Write(b []byte) (int, error) {
	if int64(len(b)) > diskBudget-w.stats.DiskBytes {
		return 0, fail("budget_exceeded", "disk index exceeds 4 GiB")
	}
	n, err := w.file.Write(b)
	if err != nil || n != len(b) {
		return n, diskError()
	}
	w.stats.DiskBytes += int64(n)
	return n, nil
}

func (d *diskIndex) init(dir string) error {
	for _, f := range []**os.File{&d.runs, &d.keys, &d.rows, &d.values} {
		var err error
		*f, err = os.CreateTemp(dir, "index-")
		if err != nil {
			return diskError()
		}
	}
	d.runWriter = bufio.NewWriterSize(diskWriter{d.runs, d.stats}, 256<<10)
	d.valueWriter = bufio.NewWriterSize(diskWriter{d.values, d.stats}, 256<<10)
	return nil
}

func (d *diskIndex) close() error {
	var err error
	for _, f := range []*os.File{d.runs, d.keys, d.rows, d.values} {
		if f != nil && f.Close() != nil {
			err = diskError()
		}
	}
	return err
}

type diskPosting [diskPostingSize]byte
type diskEntry struct {
	key string
	row diskPosting
}

func (d *diskIndex) add(key string, k *keyed, row Row, columns []string) error {
	if len(key) > diskKeyLimit {
		return fail("budget_exceeded", "disk join key too long")
	}
	var b diskPosting
	binary.LittleEndian.PutUint32(b[:], uint32(k.index))
	binary.LittleEndian.PutUint64(b[4:], math.Float64bits(k.point.Lat))
	binary.LittleEndian.PutUint64(b[12:], math.Float64bits(k.point.Lon))
	if len(k.code) == 6 {
		b[28] = k.code[5]
	}
	if len(columns) > 0 {
		data, err := json.Marshal(project(row, columns))
		if err != nil || len(data) > 8<<20 || d.valuePos+int64(len(data)) > 2<<30 {
			return fail("budget_exceeded", "right projection exceeds 8 MiB per row or 2 GiB in total")
		}
		binary.LittleEndian.PutUint32(b[20:], uint32(d.valuePos))
		binary.LittleEndian.PutUint32(b[24:], uint32(len(data)))
		if _, err = d.valueWriter.Write(data); err != nil {
			return err
		}
		d.valuePos += int64(len(data))
	}
	d.batch = append(d.batch, diskEntry{key, b})
	d.batchBytes += len(key) + 64
	if d.batchBytes >= diskRunBytes {
		return d.spill()
	}
	return nil
}

func (p diskPosting) offset() int { return int(binary.LittleEndian.Uint32(p[:])) }
func (p diskPosting) point() Point {
	return Point{Lat: math.Float64frombits(binary.LittleEndian.Uint64(p[4:])), Lon: math.Float64frombits(binary.LittleEndian.Uint64(p[12:]))}
}

func (d *diskIndex) projection(p diskPosting) (Row, error) {
	n := binary.LittleEndian.Uint32(p[24:])
	if n == 0 {
		return nil, nil
	}
	if n > 8<<20 {
		return nil, diskError()
	}
	b := make([]byte, n)
	var row Row
	if _, err := d.values.ReadAt(b, int64(binary.LittleEndian.Uint32(p[20:]))); err != nil || json.Unmarshal(b, &row) != nil {
		return nil, diskError()
	}
	return row, nil
}

func compareEntry(a, b diskEntry) int {
	if n := cmp.Compare(a.key, b.key); n != 0 {
		return n
	}
	return cmp.Compare(a.row.offset(), b.row.offset())
}

func (d *diskIndex) spill() error {
	if len(d.batch) == 0 {
		return nil
	}
	if len(d.chunks) >= diskMaxRuns {
		return fail("budget_exceeded", "too many sorted runs for disk index")
	}
	slices.SortFunc(d.batch, compareEntry)
	start := d.runPos
	var b [2]byte
	for i := range d.batch {
		e := &d.batch[i]
		binary.LittleEndian.PutUint16(b[:], uint16(len(e.key)))
		if _, err := d.runWriter.Write(b[:]); err != nil {
			return err
		}
		if _, err := d.runWriter.WriteString(e.key); err != nil {
			return err
		}
		if _, err := d.runWriter.Write(e.row[:]); err != nil {
			return err
		}
		d.runPos += int64(2 + len(e.key) + diskPostingSize)
	}
	d.chunks = append(d.chunks, &diskRun{r: bufio.NewReaderSize(io.NewSectionReader(d.runs, start, d.runPos-start), 64<<10), remaining: len(d.batch)})
	d.stats.DiskRuns++
	clear(d.batch)
	d.batch = d.batch[:0]
	d.batchBytes = 0
	return nil
}

type diskRun struct {
	r         *bufio.Reader
	remaining int
	entry     diskEntry
}

func (s *diskRun) next() error {
	var b [2]byte
	if _, err := io.ReadFull(s.r, b[:]); err != nil {
		return diskError()
	}
	size := int(binary.LittleEndian.Uint16(b[:]))
	if size > diskKeyLimit {
		return diskError()
	}
	text, err := s.r.Peek(size)
	if err != nil {
		return diskError()
	}
	s.entry.key = string(text)
	_, _ = s.r.Discard(size)
	if _, err = io.ReadFull(s.r, s.entry.row[:]); err != nil {
		return diskError()
	}
	s.remaining--
	return nil
}

type diskHeap []*diskRun

func (h diskHeap) Len() int           { return len(h) }
func (h diskHeap) Less(i, j int) bool { return compareEntry(h[i].entry, h[j].entry) < 0 }
func (h diskHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *diskHeap) Push(x any)        { *h = append(*h, x.(*diskRun)) }
func (h *diskHeap) Pop() any {
	i := len(*h) - 1
	x := (*h)[i]
	(*h)[i] = nil
	*h = (*h)[:i]
	return x
}

// Sparse anchors keep only the first key of each page in memory. All
// remaining full keys and group spans are looked up on disk.
type diskAnchor struct {
	first       string
	pos         int64
	size, count int
}
type diskSpan struct{ start, count int }
type diskPage struct {
	id      int
	data    []byte
	offsets [diskPageKeys]int
}

func (d *diskIndex) merge(ctx context.Context) error {
	if err := d.spill(); err != nil {
		return err
	}
	d.batch = nil
	if err := d.runWriter.Flush(); err != nil {
		return err
	}
	if err := d.valueWriter.Flush(); err != nil {
		return err
	}
	h := diskHeap(d.chunks)
	for _, r := range h {
		if err := r.next(); err != nil {
			return err
		}
	}
	heap.Init(&h)
	rows := bufio.NewWriterSize(diskWriter{d.rows, d.stats}, 256<<10)
	keys := bufio.NewWriterSize(diskWriter{d.keys, d.stats}, 256<<10)
	var pos int64
	var b [10]byte
	anchorBytes := 0
	n := 0
	for len(h) > 0 {
		first, key := n, h[0].entry.key
		for len(h) > 0 && h[0].entry.key == key {
			if n%1024 == 0 && ctx.Err() != nil {
				return ctx.Err()
			}
			if _, err := rows.Write(h[0].entry.row[:]); err != nil {
				return err
			}
			n++
			if h[0].remaining == 0 {
				heap.Pop(&h)
			} else {
				if err := h[0].next(); err != nil {
					return err
				}
				heap.Fix(&h, 0)
			}
		}
		length := len(b) + len(key)
		j := len(d.directory) - 1
		if j < 0 || d.directory[j].count == diskPageKeys || d.directory[j].size+length > diskPageBytes {
			anchorBytes += len(key) + 48
			if anchorBytes > 64<<20 {
				return fail("budget_exceeded", "sparse key directory exceeds the 64 MiB estimate")
			}
			d.directory = append(d.directory, diskAnchor{first: key, pos: pos})
			j++
		}
		binary.LittleEndian.PutUint16(b[:], uint16(len(key)))
		binary.LittleEndian.PutUint32(b[2:], uint32(first))
		binary.LittleEndian.PutUint32(b[6:], uint32(n-first))
		if _, err := keys.Write(b[:]); err != nil {
			return err
		}
		if _, err := keys.WriteString(key); err != nil {
			return err
		}
		d.directory[j].size += length
		d.directory[j].count++
		pos += int64(length)
		d.stats.KeyGroups++
	}
	if err := keys.Flush(); err != nil {
		return err
	}
	d.indexed = n
	return rows.Flush()
}

func (d *diskIndex) lookup(key string) (diskSpan, error) {
	i := sort.Search(len(d.directory), func(i int) bool { return d.directory[i].first > key }) - 1
	if i < 0 {
		return diskSpan{}, nil
	}
	a := d.directory[i]
	p := &d.pageCache[i%len(d.pageCache)]
	if p.id != i+1 {
		if p.data == nil {
			p.data = make([]byte, diskPageBytes)
		}
		data := p.data[:a.size]
		if _, err := d.keys.ReadAt(data, a.pos); err != nil {
			return diskSpan{}, diskError()
		}
		off := 0
		for j := 0; j < a.count; j++ {
			if off+10 > len(data) {
				return diskSpan{}, diskError()
			}
			p.offsets[j] = off
			off += 10 + int(binary.LittleEndian.Uint16(data[off:]))
		}
		if off != len(data) {
			return diskSpan{}, diskError()
		}
		p.id = i + 1
	}
	equal := func(j int) int {
		b := p.data[p.offsets[j]:]
		n := int(binary.LittleEndian.Uint16(b))
		return cmp.Compare(string(b[10:10+n]), key)
	}
	j := sort.Search(a.count, func(j int) bool { return equal(j) >= 0 })
	if j == a.count || equal(j) != 0 {
		return diskSpan{}, nil
	}
	b := p.data[p.offsets[j]:]
	span := diskSpan{int(binary.LittleEndian.Uint32(b[2:])), int(binary.LittleEndian.Uint32(b[6:]))}
	if span.start < 0 || span.count < 1 || span.count > d.indexed-span.start {
		return diskSpan{}, diskError()
	}
	return span, nil
}

const diskBlockRows = 256

type diskBlock struct {
	id, n int
	rows  [diskBlockRows * diskPostingSize]byte
}

func (d *diskIndex) posting(i int) (diskPosting, error) {
	page := i / diskBlockRows
	b := &d.rowCache[page%len(d.rowCache)]
	if b.id != page+1 {
		n, err := d.rows.ReadAt(b.rows[:], int64(page*len(b.rows)))
		if err != nil && !errors.Is(err, io.EOF) {
			return diskPosting{}, diskError()
		}
		b.id, b.n = page+1, n
	}
	start := i % diskBlockRows * diskPostingSize
	if start+diskPostingSize > b.n {
		return diskPosting{}, diskError()
	}
	return diskPosting(b.rows[start : start+diskPostingSize]), nil
}
