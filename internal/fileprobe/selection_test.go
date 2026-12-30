package fileprobe

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestNullableLayerGeometry(t *testing.T) {
	b := gpProjectionFixture(t, "features", gpPointSQL)
	gpTestLeaf(b, 5, gpTestRecord(nil, nil, 7, "É", nil, nil))
	s, e := ReadLayer(bytes.NewReader(b), int64(len(b)), "sites", false, 2)
	if e != nil || len(s.Features) != 1 || s.Features[0].WKB != nil || s.Features[0].Values["p"] != "É" {
		t.Fatal("lost attributes of unlocated row", e)
	}
}

func TestLayerSelection(t *testing.T) {
	b := gpProjectionFixture(t, "features", gpPointSQL)
	gpTestLeaf(b, 5, gpTestRecord(nil, gpPoint(), 7, "É", nil, nil))
	size := int64(len(b))
	if s, e := ReadLayer(bytes.NewReader(b), size, "sites", false, 1); e != nil || s.EPSG != 0 || s.SRID != 1 {
		t.Fatal("local code should not imply authority", e)
	}
	gpTestLeaf(b, 3, gpTestRecord("sample", 1, "EPSG", 42, "local definition", ""))
	for _, raster := range []bool{false, true} {
		src := b
		if raster {
			src = rasterFixture(t, true)
		}
		n := int64(len(src))
		raw, s, e := CaptureLayer(bytes.NewReader(src), n, n, snapshot.Hash(src), "", raster, 2)
		if e != nil || s.Count() == 0 || (!raster && (s.EPSG != 42 || s.Features[0].Values["p"] != "É")) {
			t.Fatal(s, e)
		}
		if got, err := ReplayLayer(raw); err != nil || !reflect.DeepEqual(got, s) {
			t.Fatal("different sample", err)
		}
		var env layerPages
		if json.Unmarshal(raw, &env) != nil {
			t.Fatal("invalid capture")
		}
		env.Blocks[8] ^= 1
		changed, _ := json.Marshal(env)
		for _, bad := range [][]byte{raw[:len(raw)-1], changed, append(raw, ' '), bytes.Replace(raw, []byte("sites"), []byte("extra"), 1)} {
			if _, e := ReplayLayer(bad); e == nil {
				t.Fatal("invalid capture accepted")
			}
		}
	}
	if _, _, e := CaptureLayer(bytes.NewReader(b), size, 1024, snapshot.Hash(b[:1024]), "", false, 1); e == nil {
		t.Fatal("missing feature pages accepted")
	}
}
