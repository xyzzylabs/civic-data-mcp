package fileprobe

import (
	"bytes"
	"errors"
	"hash/crc32"
	"io"
)

// GPP1 is a transcript of the v1 probe's exact ReadAt calls. All numbers
// are big endian. After the magic and uint64 file size, each uint64 offset
// precedes the bytes requested at that step. The probe supplies the lengths.
// A final IEEE CRC32 detects accidental damage. Pin the whole sample digest
// separately for provenance. A change to the read sequence requires a new
// format version to preserve compatibility.
const gpSampleMagic = "GPP1"

type gpSampleRead func([]byte, int64) (int, error)

func (read gpSampleRead) ReadAt(p []byte, off int64) (int, error) {
	return read(p, off)
}

// CapturePages records a successful observation, including at most 16 MiB
// of page data and framing combined. It returns no partial samples.
func CapturePages(src io.ReaderAt, size int64) ([]byte, error) {
	raw := gpBE.AppendUint64([]byte(gpSampleMagic), uint64(size))
	read := gpSampleRead(func(p []byte, off int64) (int, error) {
		// Reserve eight bytes for this offset and four for the checksum.
		if src == nil || len(p) > gpReadBudget-len(raw)-12 || !gpReadAt(src, p, off) {
			return 0, io.ErrUnexpectedEOF
		}
		raw = gpBE.AppendUint64(raw, uint64(off))
		raw = append(raw, p...)
		return len(p), nil
	})
	if level, count, _ := GeoPackageReader(read, size); level != "rows" || count < 1 {
		return nil, errors.New("no complete GeoPackage sample")
	}
	return gpBE.AppendUint32(raw, crc32.ChecksumIEEE(raw)), nil
}

// ReplayPages validates the framing and repeats the probe without a source.
// Missing, reordered or unused reads invalidate the entire sample.
func ReplayPages(raw []byte) (level string, count int, reason string) {
	return gpReplay(raw, nil)
}

func gpReplay(raw []byte, pages gpStoredPages) (level string, count int, reason string) {
	const invalid = "invalid_geopackage_sample"
	end := len(raw) - 4
	if len(raw) > gpReadBudget || end < 12 || string(raw[:4]) != gpSampleMagic || gpBE.Uint32(raw[end:]) != crc32.ChecksumIEEE(raw[:end]) {
		return "review", 0, invalid
	}
	size := int64(gpBE.Uint64(raw[4:]))
	data := raw[12:end]
	read := gpSampleRead(func(p []byte, off int64) (int, error) {
		if len(data) < 8+len(p) || gpBE.Uint64(data) != uint64(off) {
			return 0, io.ErrUnexpectedEOF
		}
		copy(p, data[8:])
		if pages != nil {
			// Every read is a multiple of the minimum SQLite page size.
			if off%512 != 0 || len(p)%512 != 0 {
				return 0, io.ErrUnexpectedEOF
			}
			saved := bytes.Clone(p)
			for i := 0; i < len(saved); i += 512 {
				pages[off+int64(i)] = saved[i : i+512]
			}
		}
		data = data[8+len(p):]
		return len(p), nil
	})
	level, count, reason = GeoPackageReader(read, size)
	if level != "rows" || count < 1 || len(data) != 0 {
		return "review", 0, invalid
	}
	return level, count, reason
}

// OpenPages first verifies a GPP1 sample by replaying the original probe.
// Its sparse reader exposes only the captured byte ranges. A hole returns
// io.EOF, never zero-filled data. The size is that of the source database.
func OpenPages(raw []byte) (io.ReaderAt, int64, error) {
	pages := gpStoredPages{}
	if level, _, _ := gpReplay(raw, pages); level != "rows" {
		return nil, 0, errors.New("invalid GeoPackage sample")
	}
	return pages, int64(gpBE.Uint64(raw[4:])), nil
}

type gpStoredPages map[int64][]byte

func (pages gpStoredPages) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) {
		start := off - off%512
		chunk, ok := pages[start]
		if !ok {
			return n, io.EOF
		}
		copied := copy(p[n:], chunk[off-start:])
		off += int64(copied)
		n += copied
	}
	return n, nil
}
