package fileprobe

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"math"
	"strings"
	"testing"
)

func sampleZIP(t *testing.T, method uint16, pairs ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for i := 0; i < len(pairs); i += 2 {
		member, err := w.CreateHeader(&zip.FileHeader{Name: pairs[i], Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = member.Write([]byte(pairs[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func wantArchive(t *testing.T, b []byte, kind string, complete bool, want string, count int) string {
	t.Helper()
	level, n, reason := Archive(b, kind, complete)
	if level != want || n != count || reason == "" || strings.ContainsAny(reason, "./\\") {
		t.Fatalf("%s (%d bytes, complete %v) got %s %d %q, want %s %d", kind, len(b), complete, level, n, reason, want, count)
	}
	return reason
}

func TestArchiveCSV(t *testing.T) {
	const csv = "key,name\r\n1,first\r\n2,\"other, second\""
	for _, method := range []uint16{zip.Deflate, zip.Store} {
		z := sampleZIP(t, method, "info.bin", "opaque", "nested/sample.csv", csv)
		end := bytes.Index(z, []byte("PK\x01\x02"))
		wantArchive(t, z, "zip", true, "rows", 2)
		wantArchive(t, z[:end], "zip", false, "rows", 2)
		wantArchive(t, z[:end], "zip", true, "review", 0)
		wantArchive(t, z, "kmz", true, "review", 0)
		z[end-12] ^= 1 // Last local descriptor CRC.
		wantArchive(t, z[:end], "zip", false, "review", 0)
		wantArchive(t, z, "zip", true, "review", 0)
	}
	wantArchive(t, sampleZIP(t, zip.Store), "zip", true, "empty", 0)
	wantArchive(t, sampleZIP(t, zip.Store, "opaque.bin", "not rows"), "zip", true, "structure", 0)
	wantArchive(t, sampleZIP(t, zip.Deflate, "sample.csv", "<html>not,data\n1,2"), "zip", true, "structure", 0)
}

func TestLegacyFlatMember(t *testing.T) {
	b := sampleZIP(t, zip.Store, "x1.csv", "key,value\n1,2\n")
	b[31] = 0x95
	wantArchive(t, b, "zip", false, "rows", 1)
	b[7] |= 0x08
	wantArchive(t, b, "zip", false, "review", 0)
	b[7] &^= 0x08
	b[30] = '\\'
	wantArchive(t, b, "zip", false, "review", 0)
}

func TestArchivePrefix(t *testing.T) {
	// Stored local member, known size, last line cut during the range.
	const body = "key,name\n1,first\n2,second\n"
	const name = "sample.csv"
	h := make([]byte, 30)
	copy(h, "PK\x03\x04")
	h[4], h[26], h[18], h[22] = 10, byte(len(name)), byte(len(body)), byte(len(body))
	binary.LittleEndian.PutUint32(h[14:], crc32.ChecksumIEEE([]byte(body)))
	b := append(h, name+body...)
	wantArchive(t, b[:len(b)-4], "zip", false, "rows", 1)
	wantArchive(t, b[:len(b)-10], "zip", false, "structure", 0)
	wantArchive(t, b, "zip", false, "rows", 2)
	b[14] ^= 1
	wantArchive(t, b, "zip", false, "review", 0)
	b[6] = 1
	wantArchive(t, b, "zip", false, "review", 0)
	// A small compressed range may expand far beyond the shared sample cap.
	z := sampleZIP(t, zip.Deflate, name, "a,b\n"+strings.Repeat("x,y\n", archiveWindow))
	wantArchive(t, z, "zip", false, "rows", (archiveWindow-4)/4)
	wantArchive(t, z, "zip", true, "rows", (archiveWindow-4)/4)
}

func TestArchiveGTFSAndKMZ(t *testing.T) {
	z := sampleZIP(t, zip.Deflate, "stops.txt", "stop_id,stop_name\n1,test\n", "stop_times.txt", "")
	if why := wantArchive(t, z, "gtfs", true, "rows", 1); why != "zip_gtfs_records_without_stop_times" {
		t.Fatal(why)
	}
	z = sampleZIP(t, zip.Deflate, "stops.txt", "wrong,name\n1,test\n")
	wantArchive(t, z, "gtfs", true, "structure", 0)
	const kml = "<kml><Placemark><Point><coordinates>1,2,0</coordinates></Point></Placemark></kml>"
	wantArchive(t, sampleZIP(t, zip.Deflate, "doc.kml", kml), "kmz", true, "rows", 1)
	for _, s := range []string{"<kml/>", strings.Replace(kml, "1,2", "1,91", 1), strings.Replace(kml, "1,2,0", "1,2,0 1,bad", 1), kml[:len(kml)-12]} {
		wantArchive(t, sampleZIP(t, zip.Deflate, "doc.kml", s), "kmz", true, "structure", 0)
	}
}

func TestArchiveRefusals(t *testing.T) {
	for _, complete := range []bool{false, true} {
		wantArchive(t, []byte("<html>redirect"), "zip", complete, "review", 0)
		wantArchive(t, []byte("PK\x03\x04"), "zip", complete, "review", 0)
		wantArchive(t, sampleZIP(t, zip.Deflate, "../x.csv", "key,label\n1,test\n"), "zip", complete, "review", 0)
		wantArchive(t, nil, "unsupported", complete, "review", 0)
	}
	wantArchive(t, make([]byte, archiveWindow+1), "zip", false, "review", 0)
	wantArchive(t, make([]byte, (2<<20)+1), "zip", true, "review", 0)
}

func TestArchiveShape(t *testing.T) {
	be, le := binary.BigEndian, binary.LittleEndian
	s := make([]byte, 128)
	be.PutUint32(s, 9994)
	be.PutUint32(s[24:], 64)
	le.PutUint32(s[28:], 1000)
	le.PutUint32(s[32:], 1)
	be.PutUint32(s[100:], 1)
	be.PutUint32(s[104:], 10)
	le.PutUint32(s[108:], 1)
	wantArchive(t, s, "shp", true, "rows", 1)
	wantArchive(t, s[:120], "shp", false, "structure", 0)
	wantArchive(t, s[:120], "shp", true, "review", 0)
	wantArchive(t, sampleZIP(t, zip.Deflate, "test.shp", string(s)), "shp", true, "rows", 1)
	le.PutUint64(s[112:], math.Float64bits(math.NaN()))
	wantArchive(t, s, "shp", true, "review", 0)
	be.PutUint32(s[24:], 50)
	wantArchive(t, s[:100], "shp", true, "empty", 0)
	s = append(s[:108], make([]byte, 112)...)
	be.PutUint32(s[24:], 110)
	be.PutUint32(s[104:], 56)
	le.PutUint32(s[32:], 5)
	le.PutUint32(s[108:], 5)
	le.PutUint32(s[144:], 1)
	le.PutUint32(s[148:], 4)
	le.PutUint64(s[172:], math.Float64bits(1))
	le.PutUint64(s[196:], math.Float64bits(1))
	wantArchive(t, s, "shp", true, "rows", 1)
	s[204] = 1 // Open polygon ring.
	wantArchive(t, s, "shp", true, "review", 0)
	s[204] = 0
	le.PutUint32(s[144:], math.MaxUint32)
	wantArchive(t, s, "shp", true, "review", 0)
}

func TestArchiveDBF(t *testing.T) {
	b := make([]byte, 68)
	b[0], b[4], b[8], b[10] = 3, 1, 65, 3
	b[32], b[43], b[48], b[64] = 'a', 'C', 2, 13
	copy(b[65:], " ab")
	wantArchive(t, sampleZIP(t, zip.Store, "test.dbf", string(b)), "shp", true, "rows", 1)
	b[65] = '*' // Deleted row.
	wantArchive(t, sampleZIP(t, zip.Store, "test.dbf", string(b)), "shp", true, "structure", 0)
}

func TestArchive7z(t *testing.T) {
	b := make([]byte, 34)
	copy(b, "7z\xbc\xaf\x27\x1c\x00\x04")
	b[20], b[32] = 2, 1
	le := binary.LittleEndian
	le.PutUint32(b[28:], crc32.ChecksumIEEE(b[32:]))
	le.PutUint32(b[8:], crc32.ChecksumIEEE(b[12:32]))
	wantArchive(t, b, "7z", true, "structure", 0)
	wantArchive(t, b[:32], "application/x-7z-compressed", false, "structure", 0)
	wantArchive(t, b[:32], "7z", true, "review", 0)
	b[33] ^= 1
	wantArchive(t, b, "7z", true, "review", 0)
	b[20] ^= 1
	wantArchive(t, b, "7z", false, "review", 0)
}
