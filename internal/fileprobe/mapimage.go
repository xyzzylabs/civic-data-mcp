package fileprobe

import (
	"bytes"
	"image/jpeg"
	"image/png"
)

// MapImage checks a single complete raster. A map result counts one
// nonuniform image, without asserting what it depicts or how many features
// it contains. The caller supplies the dimensions requested from the service.
func MapImage(data []byte, width, height int) (level string, count int, reason string) {
	if len(data) == 0 || len(data) > 2<<20 {
		return "review", 0, "map_image_size"
	}
	if width < 1 || height < 1 || width > 1024 || height > 1024 {
		return "review", 0, "map_image_dimensions"
	}

	// Select only these two decoders, even if other packages register formats.
	config, decode := png.DecodeConfig, png.Decode
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
	case bytes.HasPrefix(data, []byte("\xff\xd8")):
		if !bytes.HasSuffix(data, []byte("\xff\xd9")) {
			return "review", 0, "invalid_map_image"
		}
		config, decode = jpeg.DecodeConfig, jpeg.Decode
	default:
		return "review", 0, "unsupported_map_image"
	}

	// Check the advertised dimensions before allocating the raster.
	c, err := config(bytes.NewReader(data))
	if err != nil {
		return "review", 0, "invalid_map_image"
	}
	if c.Width != width || c.Height != height {
		return "review", 0, "map_image_dimensions"
	}
	reader := bytes.NewReader(data)
	img, err := decode(reader)
	if err != nil || reader.Len() != 0 || img.Bounds().Dx() != width || img.Bounds().Dy() != height {
		return "review", 0, "invalid_map_image"
	}

	// RGBA is alpha-premultiplied. Hidden color differences are invisible,
	// while a single color drawn on a transparent background is nonuniform.
	r, g, b, a := img.At(0, 0).RGBA()
	for y := range height {
		for x := range width {
			rr, gg, bb, aa := img.At(x, y).RGBA()
			if r != rr || g != gg || b != bb || a != aa {
				return "map", 1, "nonuniform_map_image"
			}
		}
	}
	if a == 0 {
		return "blank", 0, "transparent_map_image"
	}
	return "blank", 0, "uniform_map_image"
}
