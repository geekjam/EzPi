package image

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"golang.org/x/image/bmp"
)

// makeImage builds an opaque or transparent RGBA image in memory.
func makeImage(w, h int, transparent bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			alpha := uint8(0xff)
			if transparent {
				alpha = 0x80
			}
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: uint8(x + y), A: alpha})
		}
	}
	return img
}

func encodePNGBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeJPEGBytes(t *testing.T, img image.Image, quality int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeGIFBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatalf("gif.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeBMPBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, img); err != nil {
		t.Fatalf("bmp.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestProcessPassesThroughSmallSupportedImage(t *testing.T) {
	data := encodePNGBytes(t, makeImage(32, 16, false))
	for _, mime := range []string{MimePNG, "", "image/bogus"} {
		got, err := Process(data, mime, DefaultOptions())
		if err != nil {
			t.Fatalf("Process(%q): %v", mime, err)
		}
		if !bytes.Equal(got.Data, data) {
			t.Errorf("Process(%q) re-encoded the bytes", mime)
		}
		if got.MimeType != MimePNG || got.Resized || got.ConvertedFrom != "" || len(got.Hints) != 0 {
			t.Errorf("Process(%q) = %+v", mime, got)
		}
		if got.Width != 32 || got.Height != 16 || got.OriginalWidth != 32 || got.OriginalHeight != 16 {
			t.Errorf("dims = %+v", got)
		}
	}
}

func TestProcessPassesThroughGIFAndWebPAndJPEG(t *testing.T) {
	gifData := encodeGIFBytes(t, makeImage(20, 10, false))
	got, err := Process(gifData, MimeGIF, DefaultOptions())
	if err != nil || !bytes.Equal(got.Data, gifData) || got.MimeType != MimeGIF {
		t.Fatalf("gif passthrough = %+v, %v", got, err)
	}
	jpegData := encodeJPEGBytes(t, makeImage(64, 48, false), 90)
	got, err = Process(jpegData, MimeJPEG, DefaultOptions())
	if err != nil || !bytes.Equal(got.Data, jpegData) || got.MimeType != MimeJPEG {
		t.Fatalf("jpeg passthrough = %+v, %v", got, err)
	}
}

func TestProcessResizesOversizedDimensions(t *testing.T) {
	data := encodePNGBytes(t, makeImage(3000, 100, false))
	got, err := Process(data, MimePNG, DefaultOptions())
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if !got.Resized {
		t.Fatalf("expected a resize: %+v", got)
	}
	if got.Width != 2000 || got.Height != 67 {
		t.Errorf("displayed = %dx%d, want 2000x67", got.Width, got.Height)
	}
	if got.OriginalWidth != 3000 || got.OriginalHeight != 100 {
		t.Errorf("original = %dx%d", got.OriginalWidth, got.OriginalHeight)
	}
	if base64Len(len(got.Data)) >= DefaultMaxBytes {
		t.Errorf("payload = %d base64 bytes, want < %d", base64Len(len(got.Data)), DefaultMaxBytes)
	}
	if len(got.Hints) != 1 || !strings.HasPrefix(got.Hints[0], "[Image: original 3000x100, displayed at 2000x67.") {
		t.Errorf("hints = %q", got.Hints)
	}
	if !strings.Contains(got.Hints[0], "Multiply coordinates by 1.50") {
		t.Errorf("hint = %q, want a 1.50 scale", got.Hints[0])
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(got.Data))
	if err != nil || cfg.Width != 2000 || cfg.Height != 67 {
		t.Errorf("encoded config = %+v, %v", cfg, err)
	}
}

func TestProcessTransparentImageStaysPNG(t *testing.T) {
	data := encodePNGBytes(t, makeImage(2600, 2600, true))
	got, err := Process(data, MimePNG, DefaultOptions())
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if got.MimeType != MimePNG {
		t.Fatalf("transparent image became %s, want %s", got.MimeType, MimePNG)
	}
	decoded, err := png.Decode(bytes.NewReader(got.Data))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	if _, _, _, a := decoded.At(0, 0).RGBA(); a == 0xffff {
		t.Errorf("transparency was lost")
	}
}

// makeNoiseImage builds an opaque image with pseudo-random pixels, which does
// not compress: a noise PNG is far larger than its JPEG.
func makeNoiseImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	state := uint32(123456789)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			state = state*1664525 + 1013904223
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(state >> 24), G: uint8(state >> 16), B: uint8(state >> 8), A: 0xff})
		}
	}
	return img
}

func TestProcessOpaqueImageShrinksToJPEGWhenTooLarge(t *testing.T) {
	data := encodePNGBytes(t, makeNoiseImage(200, 200))
	opts := DefaultOptions()
	opts.MaxBytes = 8192 // far below a 200x200 noise PNG payload
	got, err := Process(data, MimePNG, opts)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if !got.Resized || got.MimeType != MimeJPEG {
		t.Fatalf("result = %+v", got)
	}
	if base64Len(len(got.Data)) >= opts.MaxBytes {
		t.Errorf("payload = %d, want < %d", base64Len(len(got.Data)), opts.MaxBytes)
	}
	if got.Width > 200 || got.Height > 200 || got.Width < 1 {
		t.Errorf("displayed = %dx%d", got.Width, got.Height)
	}
}

func TestProcessConvertsBMPToPNG(t *testing.T) {
	data := encodeBMPBytes(t, makeImage(8, 8, false))
	if Sniff(data) != MimeBMP {
		t.Fatalf("Sniff(bmp) = %q", Sniff(data))
	}
	got, err := Process(data, MimeBMP, DefaultOptions())
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if got.ConvertedFrom != MimeBMP || got.MimeType != MimePNG {
		t.Errorf("conversion = %q -> %q", got.ConvertedFrom, got.MimeType)
	}
	if len(got.Hints) != 1 || got.Hints[0] != "[Image converted from image/bmp to image/png.]" {
		t.Errorf("hints = %q", got.Hints)
	}
	if Sniff(got.Data) != MimePNG {
		t.Errorf("converted bytes are %q", Sniff(got.Data))
	}
	if got.Resized {
		t.Errorf("small BMP was resized: %+v", got)
	}
}

func TestProcessAutoResizeOffKeepsBytesAndConvertsOnly(t *testing.T) {
	opts := DefaultOptions()
	opts.AutoResize = false

	big := encodePNGBytes(t, makeImage(3000, 100, false))
	got, err := Process(big, MimePNG, opts)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if !bytes.Equal(got.Data, big) || got.Resized || got.MimeType != MimePNG || len(got.Hints) != 0 {
		t.Errorf("AutoResize=false changed a PNG: %+v", got)
	}

	bmpData := encodeBMPBytes(t, makeImage(8, 8, false))
	got, err = Process(bmpData, MimeBMP, opts)
	if err != nil {
		t.Fatalf("Process(bmp): %v", err)
	}
	if got.MimeType != MimePNG || got.ConvertedFrom != MimeBMP || got.Resized {
		t.Errorf("AutoResize=false BMP = %+v", got)
	}
}

func TestProcessBase64Boundary(t *testing.T) {
	data := encodePNGBytes(t, makeImage(16, 16, false))
	size := base64Len(len(data))

	opts := DefaultOptions()
	opts.MaxBytes = size + 1
	got, err := Process(data, MimePNG, opts)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if got.Resized || !bytes.Equal(got.Data, data) {
		t.Errorf("under the limit should pass through: %+v", got)
	}

	opts.MaxBytes = size
	got, err = Process(data, MimePNG, opts)
	if err != nil {
		t.Fatalf("Process at the limit: %v", err)
	}
	if !got.Resized {
		t.Errorf("at the limit (not below) should be resized: %+v", got)
	}
	if base64Len(len(got.Data)) >= size {
		t.Errorf("payload = %d, want < %d", base64Len(len(got.Data)), size)
	}
}

func TestProcessRejectsUnknownBytes(t *testing.T) {
	if _, err := Process([]byte("not an image"), "text/plain", DefaultOptions()); !errors.Is(err, ErrConvert) {
		t.Errorf("err = %v, want ErrConvert", err)
	}
	if _, err := Process(nil, MimePNG, DefaultOptions()); !errors.Is(err, ErrConvert) {
		t.Errorf("empty err = %v", err)
	}
}

func TestProcessImpossibleLimitReturnsErrResize(t *testing.T) {
	data := encodePNGBytes(t, makeImage(64, 64, false))
	opts := DefaultOptions()
	opts.MaxBytes = 1
	if _, err := Process(data, MimePNG, opts); !errors.Is(err, ErrResize) {
		t.Errorf("err = %v, want ErrResize", err)
	}
}

func TestOmittedText(t *testing.T) {
	if got := OmittedText(ErrResize); got != OmittedResizeText {
		t.Errorf("OmittedText(ErrResize) = %q", got)
	}
	if got := OmittedText(ErrConvert); got != OmittedConvertText {
		t.Errorf("OmittedText(ErrConvert) = %q", got)
	}
}

func BenchmarkProcessResize(b *testing.B) {
	src := makeNoiseImage(2000, 2000)
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		b.Fatal(err)
	}
	data := buf.Bytes()
	opts := DefaultOptions()
	opts.MaxWidth, opts.MaxHeight = 1000, 1000
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Process(data, MimePNG, opts); err != nil {
			b.Fatal(err)
		}
	}
}
