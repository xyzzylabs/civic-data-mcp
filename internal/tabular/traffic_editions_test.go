package tabular

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestTrafficEditionGuards(t *testing.T) {
	may := snapshot.Manifest{Bytes: 50792101, Input: snapshot.Pin{File: "2024_05_Maig_TRAMS_TRAMS.csv", SHA256: "7b58ee9acc2d0a34d79a09b53f79587abec722894d1bf6410957f4e3df0fd334"}}
	june := snapshot.Manifest{Bytes: 10288667, Input: snapshot.Pin{File: "2024_06_Juny_ITINERARIS_ITINERARIS.csv", SHA256: "283777fda73474c99c622ad28b26c05b64ba41200f337d31b69c2e5a9ebc082a"}}
	if tableByteLimit(may) != 50792101 || !HasItineraryRepeat(june) {
		t.Fatal("missing exception")
	}
	for _, change := range []func(*snapshot.Manifest){
		func(m *snapshot.Manifest) { m.Bytes++ },
		func(m *snapshot.Manifest) { m.Input.Synthetic = true },
		func(m *snapshot.Manifest) { m.Input.File = "another.csv" },
		func(m *snapshot.Manifest) { m.Input.SHA256 = snapshot.Hash([]byte("drift")) },
	} {
		a, b := may, june
		change(&a)
		change(&b)
		if tableByteLimit(a) != maxBytes || HasItineraryRepeat(b) {
			t.Fatal("exception leaked beyond the exact verified edition")
		}
	}
}

func TestItineraryPrefix(t *testing.T) {
	var block bytes.Buffer
	for i := range 78 {
		fmt.Fprintf(&block, "%d,1,20240601080555,1\r\n", i)
	}
	header := []byte("header\r\n")
	rest := []byte("78,0,20240601081000,2\r\n")
	raw := bytes.Join([][]byte{header, header, bytes.Repeat(block.Bytes(), 3), rest}, nil)
	expected := bytes.Join([][]byte{header, block.Bytes(), rest}, nil)
	before := bytes.Clone(raw)
	got, err := removeItineraryRepeat(raw)
	if err != nil || !bytes.Equal(got, expected) || !bytes.Equal(before, raw) {
		t.Fatalf("prefix or input preservation failed: %v", err)
	}
	for _, pos := range []int{0, len(header)*2 + block.Len(), len(header)*2 + 2*block.Len()} {
		corrupt := bytes.Clone(raw)
		corrupt[pos]++
		if _, err := removeItineraryRepeat(corrupt); err == nil {
			t.Fatal("unexpected repeat accepted")
		}
	}
	if _, err := removeItineraryRepeat(raw[:200]); err == nil {
		t.Fatal("short prefix accepted")
	}
}
