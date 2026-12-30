package payloadcheck

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"io/fs"
	"path"
	"strings"
	"unicode"
)

const maxEntries = 128

// Restrict archive/zip's directory allocation before opening. Only conventional
// single-disk archives with a bounded directory are supported.
func boundedDirectory(data []byte) bool {
	end := bytes.LastIndex(data, []byte("PK\x05\x06"))
	if end < 0 || len(data)-end < 22 {
		return false
	}
	record := data[end:]
	order := binary.LittleEndian
	count := order.Uint16(record[10:])
	size := order.Uint32(record[12:])
	offset := order.Uint32(record[16:])
	return order.Uint32(record[4:]) == 0 && count > 0 && count <= maxEntries &&
		order.Uint16(record[8:]) == count && size <= 256<<10 &&
		uint64(offset)+uint64(size) == uint64(end) &&
		22+int(order.Uint16(record[20:])) == len(record)
}

func verifyMember(f *zip.File) bool {
	reader, err := f.Open()
	if err != nil {
		return false
	}
	// Recompute even if the directory claims a CRC of zero.
	h := crc32.NewIEEE()
	n, err := io.Copy(h, io.LimitReader(reader, int64(f.UncompressedSize64)+1))
	closeErr := reader.Close()
	return err == nil && closeErr == nil && uint64(n) == f.UncompressedSize64 && h.Sum32() == f.CRC32
}

// No file is written or recursively opened. Verify stored and deflated members
// with limits of 16 MiB per file and 64 MiB total uncompressed.
func checkZIP(data []byte) Report {
	if !PrefixMatches("zip", data) || !boundedDirectory(data) {
		return reject("invalid_zip_directory")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) > maxEntries {
		return reject("invalid_zip_directory")
	}
	var total, compressed uint64
	entries := map[string]bool{}
	files := 0
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if len(name) > 512 || name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, ":\\") ||
			strings.IndexFunc(name, unicode.IsControl) >= 0 || f.Flags&1 != 0 || f.Method != zip.Store && f.Method != zip.Deflate {
			return reject("unsupported_zip_member")
		}
		name = strings.ToLower(name)
		if _, exists := entries[name]; exists {
			return reject("duplicate_zip_member")
		}
		dir := strings.HasSuffix(f.Name, "/")
		entries[name] = dir
		if dir {
			if f.Mode().Type() != fs.ModeDir || f.UncompressedSize64 != 0 || f.CompressedSize64 != 0 || f.CRC32 != 0 {
				return reject("unsupported_zip_member")
			}
			continue
		}
		if !f.Mode().IsRegular() {
			return reject("unsupported_zip_member")
		}
		if f.UncompressedSize64 > MaxBytes || f.CompressedSize64 > uint64(len(data)) {
			return reject("zip_size_limit")
		}
		total += f.UncompressedSize64
		compressed += f.CompressedSize64
		if total > 64<<20 || compressed > uint64(len(data)) {
			return reject("zip_size_limit")
		}
		files++
	}
	for name := range entries {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if dir, exists := entries[parent]; exists && !dir {
				return reject("conflicting_zip_paths")
			}
		}
	}
	if files == 0 || total == 0 {
		return reject("empty_zip")
	}
	for _, f := range z.File {
		if !f.Mode().IsDir() && !verifyMember(f) {
			return reject("zip_integrity")
		}
	}
	return Report{Valid: true, Level: "structure", Files: files, Reasons: []string{}}
}
