package cli

import (
	"bytes"
	"image/png"
	"os"
	"testing"
)

// TestDIBImageRealClipboardV5 decodes a CF_DIBV5 payload captured from the real
// Windows clipboard (a 16x12 bitmap copied with
// System.Windows.Forms.Clipboard::SetImage) and compares it pixel for pixel
// with the PNG it was copied from. That payload is the case x/image/bmp
// rejected: BI_BITFIELDS, alpha mask 0, and the color masks repeated after the
// 124-byte V5 header before the pixels.
func TestDIBImageRealClipboardV5(t *testing.T) {
	dib, err := os.ReadFile("testdata/clipboard-dibv5.dib")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("testdata/clipboard-source.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	img, err := dibImage(dib)
	if err != nil {
		t.Fatalf("dibImage: %v", err)
	}
	if img.Bounds() != want.Bounds() {
		t.Fatalf("bounds = %v; want %v", img.Bounds(), want.Bounds())
	}
	b := want.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r1, g1, b1, _ := img.At(x, y).RGBA()
			r2, g2, b2, _ := want.At(x, y).RGBA()
			if r1>>8 != r2>>8 || g1>>8 != g2>>8 || b1>>8 != b2>>8 {
				t.Fatalf("pixel (%d,%d) = %d,%d,%d; want %d,%d,%d",
					x, y, r1>>8, g1>>8, b1>>8, r2>>8, g2>>8, b2>>8)
			}
		}
	}
}
