package cli

import (
	"encoding/binary"
	"testing"
)

// dibBuilder assembles clipboard DIBs the way Windows does, including the
// duplicate mask table that follows a 40-byte BI_BITFIELDS header or a V5
// header whose color masks are already inside it.
type dibBuilder struct {
	headerSize  int
	width       int
	height      int // negative means top-down
	bpp         int
	compression uint32
	maskTable   int  // mask table after the header: 12 (BITFIELDS) or 16 (ALPHABITFIELDS)
	repeatMasks bool // Windows' repeated mask table ("color table") on top
	r, g, b, a  uint32
	palette     []byte // raw BGRA/BGR entries
	pixels      []byte // packed rows, already in file order
	sizeImage   int    // written into biSizeImage when > 0
}

func (d dibBuilder) build() []byte {
	rowBytes := ((d.width*d.bpp + 31) / 32) * 4
	rows := d.height
	if rows < 0 {
		rows = -rows
	}
	extra := len(d.palette) + d.maskTable + rowBytes*rows
	if d.repeatMasks {
		extra += 12
		if d.a != 0 {
			extra += 4
		}
	}
	out := make([]byte, d.headerSize+extra)
	binary.LittleEndian.PutUint32(out[0:4], uint32(d.headerSize))
	binary.LittleEndian.PutUint32(out[4:8], uint32(d.width))
	binary.LittleEndian.PutUint32(out[8:12], uint32(d.height))
	binary.LittleEndian.PutUint16(out[12:14], 1)
	binary.LittleEndian.PutUint16(out[14:16], uint16(d.bpp))
	if d.headerSize >= 36 {
		binary.LittleEndian.PutUint32(out[16:20], d.compression)
		binary.LittleEndian.PutUint32(out[20:24], uint32(len(d.pixels)))
	}
	putMask := func(at int) {
		binary.LittleEndian.PutUint32(out[at:at+4], d.r)
		binary.LittleEndian.PutUint32(out[at+4:at+8], d.g)
		binary.LittleEndian.PutUint32(out[at+8:at+12], d.b)
		if d.a != 0 {
			binary.LittleEndian.PutUint32(out[at+12:at+16], d.a)
		}
	}
	if d.headerSize >= 52 && (d.compression == biBitFields || d.compression == biAlphaBitFields) {
		putMask(40) // the V4/V5 header carries the masks itself
	}
	off := d.headerSize
	copy(out[off:], d.palette)
	off += len(d.palette)
	if d.maskTable > 0 {
		putMask(off)
		off += d.maskTable
	}
	if d.repeatMasks {
		putMask(off)
		off += 12
		if d.a != 0 {
			off += 4
		}
	}
	copy(out[off:], d.pixels)
	if d.sizeImage > 0 {
		binary.LittleEndian.PutUint32(out[20:24], uint32(d.sizeImage))
	}
	return out
}

// packRows packs per-pixel byte slices into bottom-up DIB rows. The caller
// supplies pixels in top-down screen order so a test can state expected
// colors by coordinate.
func packRows(width, height, bytesPerPixel int, topDown bool, pixel func(x, y int) []byte) []byte {
	rowBytes := (width*bytesPerPixel + 3) &^ 3
	rows := make([]byte, rowBytes*height)
	for y := 0; y < height; y++ {
		dstRow := y
		if !topDown {
			dstRow = height - 1 - y
		}
		for x := 0; x < width; x++ {
			copy(rows[dstRow*rowBytes+x*bytesPerPixel:], pixel(x, y))
		}
	}
	return rows
}

// TestDIBImageWindowsClipboardV5 covers the exact shape a real Windows
// clipboard write produces for a screenshot: a 124-byte BITMAPINFOHEADER V5
// with BI_BITFIELDS, an alpha mask of zero (opaque) and the 12 mask bytes
// repeated right after the header before the pixels.
func TestDIBImageWindowsClipboardV5(t *testing.T) {
	pixels := packRows(4, 2, 4, false, func(x, y int) []byte {
		// 0xffRRGGBB little-endian: blue, green, red, undefined.
		return []byte{uint8(x * 10), 0x40, uint8(y * 30), 0}
	})
	dib := dibBuilder{
		headerSize:  124,
		width:       4,
		height:      2,
		bpp:         32,
		compression: biBitFields,
		repeatMasks: true, // Windows writes the masks again after the header
		r:           0x00ff0000,
		g:           0x0000ff00,
		b:           0x000000ff,
		pixels:      pixels,
	}.build()
	img, err := dibImage(dib)
	if err != nil {
		t.Fatalf("dibImage: %v", err)
	}
	if img.Bounds().Dx() != 4 || img.Bounds().Dy() != 2 {
		t.Fatalf("bounds = %v", img.Bounds())
	}
	r, g, b, a := img.At(3, 0).RGBA()
	if uint8(r>>8) != 0 || uint8(g>>8) != 0x40 || uint8(b>>8) != 30 || uint8(a>>8) != 0xff {
		t.Errorf("pixel (3,0) = %d,%d,%d,%d; want 0,64,30,255", r>>8, g>>8, b>>8, a>>8)
	}
	r, g, b, a = img.At(1, 1).RGBA()
	if uint8(r>>8) != 30 || uint8(g>>8) != 0x40 || uint8(b>>8) != 10 || uint8(a>>8) != 0xff {
		t.Errorf("pixel (1,1) = %d,%d,%d,%d; want 30,64,10,255", r>>8, g>>8, b>>8, a>>8)
	}
}

// TestDIBImageV3BitFields covers a 40-byte header: the masks live in a table
// after the header and Windows repeats them once more as the "color table".
func TestDIBImageV3BitFields(t *testing.T) {
	pixels := packRows(2, 2, 4, false, func(x, y int) []byte {
		return []byte{uint8(x * 10), 0x40, uint8(y * 30), 0}
	})
	dib := dibBuilder{
		headerSize:  40,
		width:       2,
		height:      2,
		bpp:         32,
		compression: biBitFields,
		maskTable:   12, // required after a 40-byte header
		repeatMasks: true,
		r:           0x00ff0000,
		g:           0x0000ff00,
		b:           0x000000ff,
		pixels:      pixels,
	}.build()
	img, err := dibImage(dib)
	if err != nil {
		t.Fatalf("dibImage: %v", err)
	}
	r, g, b, _ := img.At(1, 1).RGBA()
	if uint8(r>>8) != 30 || uint8(g>>8) != 0x40 || uint8(b>>8) != 10 {
		t.Errorf("pixel (1,1) = %d,%d,%d; want 30,64,10", r>>8, g>>8, b>>8)
	}
}

// TestDIBImageAlphaMask keeps the alpha channel when the mask is non-zero.
func TestDIBImageAlphaMask(t *testing.T) {
	pixels := packRows(2, 1, 4, false, func(x, y int) []byte {
		if x == 0 {
			return []byte{0x00, 0x00, 0xff, 0x80} // half-transparent red
		}
		return []byte{0x00, 0xff, 0x00, 0x00} // transparent
	})
	dib := dibBuilder{
		headerSize:  124,
		width:       2,
		height:      1,
		bpp:         32,
		compression: biBitFields,
		repeatMasks: true,
		r:           0x00ff0000,
		g:           0x0000ff00,
		b:           0x000000ff,
		a:           0xff000000,
		pixels:      pixels,
	}.build()
	img, err := dibImage(dib)
	if err != nil {
		t.Fatalf("dibImage: %v", err)
	}
	_, _, _, a := img.At(0, 0).RGBA()
	if uint8(a>>8) == 0 {
		t.Error("pixel (0,0) alpha = 0, want non-zero")
	}
	_, _, _, a = img.At(1, 0).RGBA()
	if uint8(a>>8) != 0 {
		t.Errorf("pixel (1,0) alpha = %d, want 0", a>>8)
	}
}

// TestDIBImage24Bit covers the classic 24bpp BI_RGB layout.
func TestDIBImage24Bit(t *testing.T) {
	pixels := packRows(3, 2, 3, true, func(x, y int) []byte {
		return []byte{uint8(x * 20), 0x40, uint8(y * 30)} // BGR
	})
	dib := dibBuilder{
		headerSize:  40,
		width:       3,
		height:      -2, // top-down: exercises the negative height path
		bpp:         24,
		compression: biRGB,
		pixels:      pixels,
	}.build()
	img, err := dibImage(dib)
	if err != nil {
		t.Fatalf("dibImage: %v", err)
	}
	r, g, b, _ := img.At(2, 1).RGBA()
	if uint8(r>>8) != 30 || uint8(g>>8) != 0x40 || uint8(b>>8) != 40 {
		t.Errorf("pixel (2,1) = %d,%d,%d; want 30,64,40", r>>8, g>>8, b>>8)
	}
}

// TestDIBImagePaletted covers an 8bpp BI_RGB DIB with its palette.
func TestDIBImagePaletted(t *testing.T) {
	palette := make([]byte, 256*4)
	palette[1*4+0] = 0x00
	palette[1*4+1] = 0xff
	palette[1*4+2] = 0x00 // entry 1 = green
	palette[2*4+0] = 0xff
	palette[2*4+1] = 0x00
	palette[2*4+2] = 0x00 // entry 2 = blue
	pixels := packRows(2, 1, 1, false, func(x, y int) []byte {
		if x == 0 {
			return []byte{1}
		}
		return []byte{2}
	})
	dib := dibBuilder{
		headerSize:  40,
		width:       2,
		height:      1,
		bpp:         8,
		compression: biRGB,
		palette:     palette,
		pixels:      pixels,
	}.build()
	img, err := dibImage(dib)
	if err != nil {
		t.Fatalf("dibImage: %v", err)
	}
	r, g, b, _ := img.At(0, 0).RGBA()
	if uint8(r>>8) != 0 || uint8(g>>8) != 0xff || uint8(b>>8) != 0 {
		t.Errorf("pixel (0,0) = %d,%d,%d; want 0,255,0", r>>8, g>>8, b>>8)
	}
	r, g, b, _ = img.At(1, 0).RGBA()
	if uint8(r>>8) != 0 || uint8(g>>8) != 0 || uint8(b>>8) != 0xff {
		t.Errorf("pixel (1,0) = %d,%d,%d; want 0,0,255", r>>8, g>>8, b>>8)
	}
}

// TestDIBImageSubBytePaletted covers the 1bpp and 4bpp paletted layouts, where
// several pixels share a byte.
func TestDIBImageSubBytePaletted(t *testing.T) {
	// 1bpp: bit 7 of the byte is the leftmost pixel.
	pal1 := make([]byte, 2*4)
	pal1[1*4+0], pal1[1*4+1], pal1[1*4+2] = 0xff, 0x00, 0x00 // entry 1 = blue
	dib1 := dibBuilder{
		headerSize:  40,
		width:       4,
		height:      1,
		bpp:         1,
		compression: biRGB,
		palette:     pal1,
		pixels:      []byte{0xa0, 0, 0, 0}, // 1010 -> blue, black, blue, black
	}.build()
	img, err := dibImage(dib1)
	if err != nil {
		t.Fatalf("1bpp dibImage: %v", err)
	}
	if _, _, b, _ := img.At(0, 0).RGBA(); uint8(b>>8) != 0xff {
		t.Errorf("1bpp pixel (0,0) blue = %d, want 255", b>>8)
	}
	if _, _, b, _ := img.At(1, 0).RGBA(); uint8(b>>8) != 0 {
		t.Errorf("1bpp pixel (1,0) blue = %d, want 0", b>>8)
	}
	if _, _, b, _ := img.At(2, 0).RGBA(); uint8(b>>8) != 0xff {
		t.Errorf("1bpp pixel (2,0) blue = %d, want 255", b>>8)
	}

	// 4bpp: high nibble is the left pixel.
	pal4 := make([]byte, 16*4)
	pal4[3*4+1] = 0xff // entry 3 = green
	dib4 := dibBuilder{
		headerSize:  40,
		width:       2,
		height:      1,
		bpp:         4,
		compression: biRGB,
		palette:     pal4,
		pixels:      []byte{0x30, 0, 0, 0}, // entry 3 then entry 0
	}.build()
	img, err = dibImage(dib4)
	if err != nil {
		t.Fatalf("4bpp dibImage: %v", err)
	}
	if _, g, _, _ := img.At(0, 0).RGBA(); uint8(g>>8) != 0xff {
		t.Errorf("4bpp pixel (0,0) green = %d, want 255", g>>8)
	}
	if _, g, _, _ := img.At(1, 0).RGBA(); uint8(g>>8) != 0 {
		t.Errorf("4bpp pixel (1,0) green = %d, want 0", g>>8)
	}
}

// TestDIBImage16Bit covers 16bpp BI_RGB (5-5-5) and BI_BITFIELDS (5-6-5).
func TestDIBImage16Bit(t *testing.T) {
	pixels := packRows(1, 1, 2, false, func(x, y int) []byte {
		return []byte{0xe0, 0x03} // 0x03e0 = green in 5-5-5
	})
	dib := dibBuilder{headerSize: 40, width: 1, height: 1, bpp: 16, compression: biRGB, pixels: pixels}.build()
	img, err := dibImage(dib)
	if err != nil {
		t.Fatalf("dibImage: %v", err)
	}
	_, g, _, _ := img.At(0, 0).RGBA()
	if uint8(g>>8) < 0xf0 {
		t.Errorf("16bpp BI_RGB green = %d, want bright", g>>8)
	}

	pixels = packRows(1, 1, 2, false, func(x, y int) []byte {
		return []byte{0xe0, 0x07} // 0x07e0 = green in 5-6-5
	})
	dib = dibBuilder{
		headerSize:  40,
		width:       1,
		height:      1,
		bpp:         16,
		compression: biBitFields,
		maskTable:   12,
		r:           0xf800,
		g:           0x07e0,
		b:           0x001f,
		pixels:      pixels,
	}.build()
	img, err = dibImage(dib)
	if err != nil {
		t.Fatalf("dibImage 565: %v", err)
	}
	_, g, _, _ = img.At(0, 0).RGBA()
	if uint8(g>>8) < 0xf0 {
		t.Errorf("16bpp BI_BITFIELDS green = %d, want bright", g>>8)
	}
}

// TestDIBImageTruncatedRows decodes the part of a short payload that is
// present instead of failing: Windows' CF_DIB payload can be shorter than
// sizeImage promises.
func TestDIBImageTruncatedRows(t *testing.T) {
	pixels := packRows(2, 2, 4, false, func(x, y int) []byte {
		return []byte{0, 0, 0xff, 0}
	})
	dib := dibBuilder{
		headerSize:  40,
		width:       2,
		height:      2,
		bpp:         32,
		compression: biBitFields,
		maskTable:   12,
		r:           0x00ff0000,
		g:           0x0000ff00,
		b:           0x000000ff,
		pixels:      pixels[:8], // only the first (bottom) row survives
		sizeImage:   16,         // header still claims a full payload
	}.build()
	img, err := dibImage(dib)
	if err != nil {
		t.Fatalf("dibImage: %v", err)
	}
	if img.Bounds().Dy() != 2 {
		t.Fatalf("bounds = %v", img.Bounds())
	}
	// Bottom row (screen y=1) is red; the missing top row stays black.
	r, _, _, _ := img.At(0, 1).RGBA()
	if uint8(r>>8) != 0xff {
		t.Errorf("pixel (0,1) red = %d, want 255", r>>8)
	}
}

func TestDIBImageRejectsGarbage(t *testing.T) {
	if _, err := dibImage([]byte{1, 2, 3}); err == nil {
		t.Error("short DIB accepted")
	}
	bad := dibBuilder{headerSize: 40, width: 2, height: 2, bpp: 24, compression: biRGB,
		pixels: make([]byte, 8)}.build()
	binary.LittleEndian.PutUint32(bad[0:4], 7)
	if _, err := dibImage(bad); err == nil {
		t.Error("bad header size accepted")
	}
	// Rewrite the dimensions in a small DIB instead of asking dibBuilder to
	// allocate 100000 rows (40 GB): dibImage must reject the header first.
	huge := dibBuilder{headerSize: 40, width: 2, height: 2, bpp: 32, compression: biRGB,
		pixels: make([]byte, 8)}.build()
	binary.LittleEndian.PutUint32(huge[4:8], 100000)
	binary.LittleEndian.PutUint32(huge[8:12], 100000)
	if _, err := dibImage(huge); err == nil {
		t.Error("oversized DIB accepted")
	}
	rle := dibBuilder{headerSize: 40, width: 2, height: 2, bpp: 8, compression: 1,
		palette: make([]byte, 4), pixels: make([]byte, 4)}.build()
	if _, err := dibImage(rle); err == nil {
		t.Error("RLE DIB accepted")
	}
}
