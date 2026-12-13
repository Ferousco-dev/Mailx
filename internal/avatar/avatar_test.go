package avatar

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func pngOf(w, h int, c color.Color) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestProcessMakesSquareJPEG(t *testing.T) {
	out, err := Process(bytes.NewReader(pngOf(600, 300, color.RGBA{200, 10, 10, 255})))
	if err != nil {
		t.Fatal(err)
	}
	img, format, err := image.Decode(bytes.NewReader(out))
	if err != nil || format != "jpeg" {
		t.Fatalf("output is not a JPEG: %v %q", err, format)
	}
	if b := img.Bounds(); b.Dx() != Size || b.Dy() != Size {
		t.Fatalf("size = %v, want %dx%d", b, Size, Size)
	}
	r, g, _, _ := img.At(Size/2, Size/2).RGBA()
	if r>>8 < 150 || g>>8 > 60 {
		t.Fatalf("colour lost: r=%d g=%d", r>>8, g>>8)
	}
}

func TestProcessStripsOriginalBytes(t *testing.T) {
	// A JPEG with a comment segment standing in for EXIF or a hidden payload.
	var src bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 40, 40))
	_ = jpeg.Encode(&src, img, nil)
	marker := []byte("SECRET-GPS-51.5N")
	withCOM := append([]byte{0xFF, 0xD8, 0xFF, 0xFE, 0x00, byte(len(marker) + 2)}, marker...)
	withCOM = append(withCOM, src.Bytes()[2:]...)
	out, err := Process(bytes.NewReader(withCOM))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, marker) {
		t.Fatal("metadata from the upload survived")
	}
}

func TestProcessRejects(t *testing.T) {
	big := pngOf(1, 1, color.White)
	cases := map[string]struct {
		in   []byte
		want error
	}{
		"not an image":   {[]byte("<svg onload=alert(1)>"), ErrNotImage},
		"empty":          {nil, ErrNotImage},
		"too many bytes": {append(big, make([]byte, MaxUploadBytes)...), ErrTooLarge},
	}
	for name, c := range cases {
		if _, err := Process(bytes.NewReader(c.in)); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
}

// A small file that claims huge dimensions must be refused before decoding.
func TestProcessRejectsDecompressionBomb(t *testing.T) {
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewGray(image.Rect(0, 0, 8000, 8000)))
	if buf.Len() > MaxUploadBytes {
		t.Skip("test image unexpectedly large")
	}
	if _, err := Process(bytes.NewReader(buf.Bytes())); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}
