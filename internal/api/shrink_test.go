package api

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestShrinkImage(t *testing.T) {
	big := image.NewNRGBA(image.Rect(0, 0, 1200, 600))
	for y := range 600 {
		for x := range 1200 {
			if x < 600 {
				big.Set(x, y, color.NRGBA{255, 0, 0, 255}) // opaque red half, transparent other half
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, big); err != nil {
		t.Fatal(err)
	}
	out, ct := shrinkImage(buf.Bytes(), "image/png", logoWidth)
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil || ct != "image/png" {
		t.Fatalf("decode: %v %s", err, ct)
	}
	if b := img.Bounds(); b.Dx() != logoWidth || b.Dy() != logoWidth/2 {
		t.Fatalf("size %v", b)
	}
	if r, _, _, a := img.At(10, 10).RGBA(); r>>8 != 255 || a>>8 != 255 {
		t.Fatalf("opaque red kept: %v", img.At(10, 10))
	}
	if _, _, _, a := img.At(300, 10).RGBA(); a != 0 {
		t.Fatalf("transparency kept: %v", img.At(300, 10))
	}

	small := image.NewNRGBA(image.Rect(0, 0, 100, 50))
	buf.Reset()
	_ = png.Encode(&buf, small)
	if out, _ := shrinkImage(buf.Bytes(), "image/png", logoWidth); !bytes.Equal(out, buf.Bytes()) {
		t.Fatal("small logo changed")
	}
	if out, ct := shrinkImage([]byte("<svg/>"), "image/svg+xml", logoWidth); string(out) != "<svg/>" || ct != "image/svg+xml" {
		t.Fatal("unreadable format changed")
	}
}
