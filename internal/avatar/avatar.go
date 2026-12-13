// Package avatar turns an uploaded picture into the one image MailX stores:
// a 256x256 JPEG cropped from the middle. The upload is decoded and drawn
// again, so nothing from the original file survives (no EXIF, no location,
// no hidden payload); only the pixels do.
package avatar

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	_ "image/gif" // registers the GIF decoder
	"image/jpeg"
	_ "image/png" // registers the PNG decoder
	"io"
)

const (
	// MaxUploadBytes is the largest file accepted.
	MaxUploadBytes = 5 << 20
	// MaxPixels caps the decoded size so a small file can't expand into a
	// huge image in memory (a decompression bomb).
	MaxPixels = 4096 * 4096
	// Size is the side of the stored square, in pixels.
	Size = 256
)

var (
	// ErrTooLarge: the file is over MaxUploadBytes or MaxPixels.
	ErrTooLarge = errors.New("avatar: image too large")
	// ErrNotImage: not a PNG, JPEG or GIF we can read.
	ErrNotImage = errors.New("avatar: not a supported image")
)

// Process reads at most MaxUploadBytes from r and returns the stored JPEG.
func Process(r io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxUploadBytes+1))
	if err != nil {
		return nil, ErrNotImage
	}
	if len(raw) > MaxUploadBytes {
		return nil, ErrTooLarge
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg" && format != "gif") {
		return nil, ErrNotImage
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, ErrNotImage
	}
	if cfg.Width > MaxPixels/cfg.Height {
		return nil, ErrTooLarge
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, ErrNotImage
	}
	out := squareDown(src, Size)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// squareDown crops the centre square of src and shrinks it to size x size
// by averaging the source pixels under each output pixel. Transparent
// parts land on white, since JPEG has no transparency.
func squareDown(src image.Image, size int) *image.RGBA {
	b := src.Bounds()
	side := b.Dx()
	if b.Dy() < side {
		side = b.Dy()
	}
	x0 := b.Min.X + (b.Dx()-side)/2
	y0 := b.Min.Y + (b.Dy()-side)/2
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	for oy := 0; oy < size; oy++ {
		sy0, sy1 := y0+oy*side/size, y0+(oy+1)*side/size
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		for ox := 0; ox < size; ox++ {
			sx0, sx1 := x0+ox*side/size, x0+(ox+1)*side/size
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			var r, g, bl, n uint64
			for y := sy0; y < sy1; y++ {
				for x := sx0; x < sx1; x++ {
					cr, cg, cb, ca := src.At(x, y).RGBA()
					// over white: c + (1 - a) * white
					r += uint64(cr + (0xffff - ca))
					g += uint64(cg + (0xffff - ca))
					bl += uint64(cb + (0xffff - ca))
					n++
				}
			}
			dst.SetRGBA(ox, oy, color.RGBA{uint8(r / n >> 8), uint8(g / n >> 8), uint8(bl / n >> 8), 0xff})
		}
	}
	return dst
}
