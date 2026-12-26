package orthophoto

import (
	"bytes"
	"cmp"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"slices"
)

type Coverage struct {
	Status     string `json:"status"`
	Method     string `json:"method,omitempty"`
	Pixels     int    `json:"pixels,omitempty"`
	DataPixels int    `json:"data_pixels"`
}

func inspectPNG(b []byte) (Coverage, error) {
	bad := fail("source_changed", "expected a 128 by 128 ICGC PNG probe")
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width != probeSize || c.Height != probeSize {
		return Coverage{}, bad
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return Coverage{}, bad
	}
	out := Coverage{Method: "png_alpha_128", Pixels: c.Width * c.Height}
	first := color.NRGBA{}
	varied := false
	for y := 0; y < c.Height; y++ {
		for x := 0; x < c.Width; x++ {
			p := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if p.A == 0 {
				continue
			}
			if out.DataPixels == 0 {
				first = p
			} else if p != first {
				varied = true
			}
			out.DataPixels++
		}
	}
	switch {
	case out.DataPixels == 0:
		out.Status = "empty"
	case !varied:
		out.Status = "uniform"
	case out.DataPixels == out.Pixels:
		out.Status = "full"
	default:
		out.Status = "partial"
	}
	return out, nil
}

// JPEG has no alpha mask. Count pixels with non-extreme luma and require
// real tonal variation. Never use this count to infer a geographic area.
const grid = 32

type sample [grid * grid]byte

func signal(y byte) bool { return y >= 5 && y <= 250 }
func inspectJPEG(ctx context.Context, b []byte, f Frame) (Coverage, sample, error) {
	var s sample
	bad := fail("source_changed", "expected a complete JPEG at the requested dimensions")
	c, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width != f.Width || c.Height != f.Height {
		return Coverage{}, s, bad
	}
	if err = ctx.Err(); err != nil {
		return Coverage{}, s, err
	}
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		return Coverage{}, s, bad
	}
	var pixels []byte
	var stride int
	switch v := img.(type) {
	case *image.YCbCr:
		pixels, stride = v.Y, v.YStride
	case *image.Gray:
		pixels, stride = v.Pix, v.Stride
	default:
		return Coverage{}, s, bad
	}
	cov := Coverage{Pixels: c.Width * c.Height, Method: "jpeg_luma_5_to_250", Status: "signal"}
	minY, maxY := byte(255), byte(0)
	for y := 0; y < c.Height; y++ {
		if err := ctx.Err(); err != nil {
			return Coverage{}, s, err
		}
		for _, v := range pixels[y*stride : y*stride+c.Width] {
			if signal(v) {
				cov.DataPixels++
			}
			minY, maxY = min(minY, v), max(maxY, v)
		}
	}
	if cov.DataPixels == 0 {
		cov.Status = "empty"
	} else if maxY-minY < 3 {
		cov.Status = "uniform"
	}
	for i := range s {
		x, y := i%grid, i/grid
		s[i] = pixels[((2*y+1)*c.Height/(2*grid))*stride+(2*x+1)*c.Width/(2*grid)]
	}
	return cov, s, nil
}

type Difference struct {
	Before string   `json:"before_capture_id"`
	After  string   `json:"after_capture_id"`
	Common int      `json:"common_samples"`
	Luma   *float64 `json:"mean_absolute_luma_difference,omitempty"`
}
type Comparison struct {
	Rows        []Receipt    `json:"rows"`
	Differences []Difference `json:"differences"`
	Note        string       `json:"note"`
}

func compare(ctx context.Context, root string, q Compare) (Comparison, error) {
	if len(q.IDs) < 2 || len(q.IDs) > maxImages {
		return Comparison{}, invalid("expected two to six capture IDs")
	}
	samples := map[string]sample{}
	out := Comparison{Note: "Each consecutive pair uses a 32 by 32 grid of pixel centres. Common samples exclude luma outside 5 to 250 in either JPEG. Luma differences (0 to 255) include colour, lighting, season, resolution and alignment effects. They do not measure physical change. Mosaic dates refer to a range."}
	for _, id := range q.IDs {
		if err := ctx.Err(); err != nil {
			return Comparison{}, err
		}
		if _, ok := samples[id]; ok {
			return Comparison{}, invalid("duplicate capture")
		}
		r, s, err := load(ctx, root, id)
		if err != nil {
			return Comparison{}, err
		}
		for _, prev := range out.Rows {
			if prev.Epoch == r.Epoch {
				return Comparison{}, invalid("expected distinct epochs")
			}
			if prev.CRS != r.CRS || !slices.Equal(prev.BBox, r.BBox) || prev.Width != r.Width || prev.Height != r.Height {
				return Comparison{}, invalid("expected identical CRS, bounds, width and height")
			}
		}
		out.Rows = append(out.Rows, r)
		samples[id] = s
	}
	slices.SortFunc(out.Rows, func(a, b Receipt) int { return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.End, b.End)) })
	for i := 1; i < len(out.Rows); i++ {
		a, b := out.Rows[i-1], out.Rows[i]
		d := Difference{Before: a.ID, After: b.ID}
		sum := 0
		left, right := samples[a.ID], samples[b.ID]
		for j, u := range left {
			v := right[j]
			if signal(u) && signal(v) {
				d.Common++
				sum += int(max(u, v) - min(u, v))
			}
		}
		if d.Common > 0 {
			v := float64(sum) / float64(d.Common)
			d.Luma = &v
		}
		out.Differences = append(out.Differences, d)
	}
	return out, nil
}
