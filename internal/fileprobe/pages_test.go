package fileprobe

import (
	"bytes"
	"hash/crc32"
	"testing"
)

func TestPageSamples(t *testing.T) {
	for reason, src := range map[string][]byte{
		"geopackage_feature":   gpTestFile("features"),
		"geopackage_attribute": gpTestFile("attributes"),
		"geopackage_tile":      gpTileFixture(t),
	} {
		raw, err := CapturePages(bytes.NewReader(src), int64(len(src)))
		if err != nil {
			t.Fatal(err)
		}
		again, err := CapturePages(bytes.NewReader(src), int64(len(src)))
		if err != nil || !bytes.Equal(raw, again) {
			t.Fatal("unstable sample")
		}
		if len(raw) >= len(src) {
			t.Fatal("included unnecessary pages")
		}
		if l, n, r := ReplayPages(raw); l != "rows" || n != 1 || r != reason {
			t.Errorf("%s: got %s %d %s", reason, l, n, r)
		}
	}
}

func TestPageSampleRefusals(t *testing.T) {
	src := gpTestFile("features")
	size := int64(len(src))
	if raw, err := CapturePages(bytes.NewReader(src[:len(src)-1]), size); err == nil || raw != nil {
		t.Fatal("captured a truncated file")
	}
	if raw, err := CapturePages(nil, size); err == nil || raw != nil {
		t.Fatal("captured a missing file")
	}
	raw, err := CapturePages(bytes.NewReader(src), size)
	if err != nil {
		t.Fatal(err)
	}
	reject := func(b []byte) {
		t.Helper()
		if l, n, r := ReplayPages(b); l != "review" || n != 0 || r != "invalid_geopackage_sample" {
			t.Fatalf("got %s %d %s", l, n, r)
		}
	}
	reject(nil)
	reject(make([]byte, gpReadBudget+1))
	reject(raw[:len(raw)-1])
	bad := bytes.Clone(raw)
	bad[60] ^= 1
	reject(bad)
	// Repair the checksum after each change to exercise the parser.
	repair := func(b []byte) []byte { return gpBE.AppendUint32(b, crc32.ChecksumIEEE(b)) }
	data := raw[:len(raw)-4]
	const read = 8 + 512
	reject(repair(bytes.Clone(data[:len(data)-read])))
	reject(repair(append(bytes.Clone(data), 0)))
	for _, i := range []int{0, 11, 12, 12 + read, 12 + 8 + 68} {
		b := bytes.Clone(data)
		b[i] ^= 1
		reject(repair(b))
	}
}
