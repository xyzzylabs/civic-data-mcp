package fileprobe

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

func encodeMapImage(t *testing.T, img image.Image, format string) []byte {
	t.Helper()
	var out bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&out, img)
	case "jpeg":
		err = jpeg.Encode(&out, img, nil)
	case "gif":
		err = gif.Encode(&out, img, nil)
	default:
		t.Fatal("unknown test format")
	}
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func wantMapImage(t *testing.T, data []byte, w, h int, level string, count int, reason string) {
	t.Helper()
	got, n, why := MapImage(data, w, h)
	if got != level || n != count || why != reason {
		t.Fatalf("got %q %d %q, want %q %d %q", got, n, why, level, count, reason)
	}
}

func TestMapImage(t *testing.T) {
	flat := image.NewGray(image.Rect(0, 0, 16, 8))
	varied := image.NewGray(flat.Bounds())
	for y := range 8 {
		for x := 8; x < 16; x++ {
			varied.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	for _, format := range []string{"png", "jpeg"} {
		t.Run(format, func(t *testing.T) {
			wantMapImage(t, encodeMapImage(t, flat, format), 16, 8, "blank", 0, "uniform_map_image")
			data := encodeMapImage(t, varied, format)
			wantMapImage(t, data, 16, 8, "map", 1, "nonuniform_map_image")
			wantMapImage(t, data, 8, 16, "review", 0, "map_image_dimensions")
			wantMapImage(t, data[:len(data)-1], 16, 8, "review", 0, "invalid_map_image")
			wantMapImage(t, append(data, 0), 16, 8, "review", 0, "invalid_map_image")
		})
	}
}

func TestMapImageAlpha(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 9, 2))
	img.SetNRGBA(1, 0, color.NRGBA{R: 255})
	wantMapImage(t, encodeMapImage(t, img, "png"), 9, 2, "blank", 0, "transparent_map_image")
	img.SetNRGBA(8, 1, color.NRGBA{A: 255})
	wantMapImage(t, encodeMapImage(t, img, "png"), 9, 2, "map", 1, "nonuniform_map_image")
}

func TestMapImageBounds(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 1024, 1024))
	img.SetGray(1023, 1023, color.Gray{Y: 1})
	data := encodeMapImage(t, img, "png")
	wantMapImage(t, data, 1024, 1024, "map", 1, "nonuniform_map_image")
	for _, dims := range [][2]int{{0, 1}, {1, -1}, {1025, 1}, {1, 1025}} {
		wantMapImage(t, data, dims[0], dims[1], "review", 0, "map_image_dimensions")
	}
	wantMapImage(t, make([]byte, (2<<20)+1), 1, 1, "review", 0, "map_image_size")
	wantMapImage(t, nil, 1, 1, "review", 0, "map_image_size")
	data[len(data)-1] ^= 1 // Broken end-chunk checksum after valid headers.
	wantMapImage(t, data, 1024, 1024, "review", 0, "invalid_map_image")
}

func TestMapImageUnsupported(t *testing.T) {
	for _, data := range [][]byte{
		[]byte("<ServiceExceptionReport/>"),
		[]byte("<html>error</html>"),
		encodeMapImage(t, image.NewGray(image.Rect(0, 0, 1, 1)), "gif"),
	} {
		wantMapImage(t, data, 1, 1, "review", 0, "unsupported_map_image")
	}
	wantMapImage(t, []byte("\x89PNG\r\n\x1a\n"), 1, 1, "review", 0, "invalid_map_image")
	wantMapImage(t, []byte("\xff\xd8\xff\xd9"), 1, 1, "review", 0, "invalid_map_image")
}
