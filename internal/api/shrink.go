package api

import (
	"bytes"
	"image"
	"image/draw"
	_ "image/gif" // decoders: logos come in every format
	"image/jpeg"
	"image/png"
)

// logoWidth: width channel logos are reduced to. A tile is about 150 CSS pixels wide, 300 device pixels on a TV
// (ticket #158: logos of 1,000 pixels and more, relayed as is, made the TV decode megapixels while scrolling).
const logoWidth = 320

// maxPixels: larger images are not decoded (a small PNG can announce a huge size): relayed as is.
const maxPixels = 16 << 20

// shrinkImage reduces an image wider than width to that width (box filter, alpha kept): PNG for images with
// transparency (most logos), JPEG otherwise. Formats it cannot read (WebP, SVG), smaller images and failures come
// back unchanged.
func shrinkImage(data []byte, ct string, width int) ([]byte, string) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= width || cfg.Width*cfg.Height > maxPixels {
		return data, ct
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data, ct
	}
	b := src.Bounds()
	height := max(1, b.Dy()*width/b.Dx())
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	dst := boxScale(rgba, width, height)
	var out bytes.Buffer
	if format == "jpeg" {
		err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: 88})
		ct = "image/jpeg"
	} else {
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, dst)
		ct = "image/png"
	}
	if err != nil || out.Len() >= len(data) {
		return data, ct
	}
	return out.Bytes(), ct
}

// boxScale averages the source pixels covered by each destination pixel (premultiplied colours: no dark fringe
// around transparent edges).
func boxScale(src *image.RGBA, w, h int) *image.RGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := y*sh/h, max((y+1)*sh/h, y*sh/h+1)
		for x := range w {
			x0, x1 := x*sw/w, max((x+1)*sw/w, x*sw/w+1)
			var r, g, bl, a, n uint32
			for sy := y0; sy < y1; sy++ {
				i := sy*src.Stride + x0*4
				for sx := x0; sx < x1; sx++ {
					r += uint32(src.Pix[i])
					g += uint32(src.Pix[i+1])
					bl += uint32(src.Pix[i+2])
					a += uint32(src.Pix[i+3])
					n++
					i += 4
				}
			}
			o := y*dst.Stride + x*4
			dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2], dst.Pix[o+3] = mean(r, n), mean(g, n), mean(bl, n), mean(a, n)
		}
	}
	return dst
}

// mean of n byte values summed in sum, as a byte.
func mean(sum, n uint32) uint8 {
	return uint8(min(sum/n, 255)) // #nosec G115 -- clamped to 255
}
