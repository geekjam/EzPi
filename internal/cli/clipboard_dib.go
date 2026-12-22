package cli

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math/bits"
)

// Windows DIB layouts (wingdi.h). A clipboard bitmap is a "packed DIB": a
// BITMAPINFOHEADER family struct followed by the color table and the pixels.
const (
	biRGB            = 0
	biBitFields      = 3
	biAlphaBitFields = 6

	// maxDIBDimension and maxDIBPixels reject hostile or corrupt headers
	// before allocating the image.
	maxDIBDimension = 16384
	maxDIBPixels    = 64 << 20
)

var errInvalidDIB = errors.New("cli: invalid clipboard DIB")

// dibImage decodes a clipboard DIB into an image. It is deliberately more
// permissive than x/image/bmp, which rejects what Windows actually puts on
// the clipboard for a screenshot or a copied bitmap:
//
//   - compression BI_BITFIELDS (3) with an alpha mask of 0 (opaque) or with
//     masks other than the canonical ff0000/ff00/ff/ff000000;
//   - the color masks repeated once more right after the header (Windows
//     writes them as the DIB's "color table" even when a V4/V5 header already
//     carries them);
//   - a DIB whose payload is shorter than sizeImage promises (the last row
//     can come up short), which decodes with the missing pixels left black.
//
// 1/4/8 bpp paletted, 16 bpp, 24 bpp and 32 bpp are supported, bottom-up and
// (negative height) top-down. It is platform-independent so the conversion is
// unit-tested everywhere; only the clipboard read itself is Windows-only.
func dibImage(dib []byte) (image.Image, error) {
	if len(dib) < 16 {
		return nil, errInvalidDIB
	}
	biSize := int(binary.LittleEndian.Uint32(dib[0:4]))
	var (
		width, height int
		bpp           int
		compression   uint32
		colorsUsed    int
		maskTableLen  int
		paletteEntry  = 4
	)
	switch {
	case biSize == 12:
		// BITMAPCOREHEADER: 16-bit fields, no compression.
		width = int(binary.LittleEndian.Uint16(dib[4:6]))
		height = int(binary.LittleEndian.Uint16(dib[6:8]))
		bpp = int(binary.LittleEndian.Uint16(dib[10:12]))
		paletteEntry = 3
	default:
		if biSize < 40 || biSize > 124 || biSize > len(dib) {
			return nil, errInvalidDIB
		}
		width = int(int32(binary.LittleEndian.Uint32(dib[4:8])))
		height = int(int32(binary.LittleEndian.Uint32(dib[8:12])))
		if binary.LittleEndian.Uint16(dib[12:14]) != 1 {
			return nil, errInvalidDIB
		}
		bpp = int(binary.LittleEndian.Uint16(dib[14:16]))
		compression = binary.LittleEndian.Uint32(dib[16:20])
		if biSize >= 36 {
			colorsUsed = int(binary.LittleEndian.Uint32(dib[32:36]))
		}
	}

	// Color masks. A V4/V5 header carries them at offsets 40..56; a 40-byte
	// BITMAPINFOHEADER puts three (BI_BITFIELDS) or four (BI_ALPHABITFIELDS)
	// DWORDs directly after itself.
	var rMask, gMask, bMask, aMask uint32
	switch compression {
	case biRGB:
		switch bpp {
		case 16:
			rMask, gMask, bMask = 0x7c00, 0x03e0, 0x001f
		case 24, 32:
			rMask, gMask, bMask = 0x00ff0000, 0x0000ff00, 0x000000ff
		}
	case biBitFields, biAlphaBitFields:
		if biSize >= 52 {
			rMask = binary.LittleEndian.Uint32(dib[40:44])
			gMask = binary.LittleEndian.Uint32(dib[44:48])
			bMask = binary.LittleEndian.Uint32(dib[48:52])
			if biSize >= 56 {
				aMask = binary.LittleEndian.Uint32(dib[52:56])
			}
		} else {
			maskTableLen = 12
			if compression == biAlphaBitFields {
				maskTableLen = 16
			}
			if len(dib) < 40+maskTableLen {
				return nil, errInvalidDIB
			}
			rMask = binary.LittleEndian.Uint32(dib[40:44])
			gMask = binary.LittleEndian.Uint32(dib[44:48])
			bMask = binary.LittleEndian.Uint32(dib[48:52])
			if maskTableLen == 16 {
				aMask = binary.LittleEndian.Uint32(dib[52:56])
			}
		}
	default:
		// RLE and the rest are not produced by the clipboard.
		return nil, errInvalidDIB
	}

	offset := biSize + maskTableLen
	var palette []color.NRGBA
	if bpp >= 1 && bpp <= 8 {
		entries := colorsUsed
		if entries <= 0 || entries > 1<<bpp {
			entries = 1 << bpp
		}
		if offset+entries*paletteEntry > len(dib) {
			return nil, errInvalidDIB
		}
		for i := 0; i < entries; i++ {
			o := offset + i*paletteEntry
			palette = append(palette, color.NRGBA{dib[o+2], dib[o+1], dib[o], 0xff})
		}
		offset += entries * paletteEntry
	}

	// Windows repeats the mask table as the DIB's color table even when the
	// header already carries the masks (CF_DIBV5) or right after the V3 mask
	// table (CF_DIB). Skipping it moves the pixels three columns back.
	if compression == biBitFields || compression == biAlphaBitFields {
		if n := repeatedMaskTable(dib, offset, rMask, gMask, bMask, aMask); n > 0 {
			offset += n
		}
	}

	topDown := height < 0
	if topDown {
		height = -height
	}
	if width <= 0 || height <= 0 || width > maxDIBDimension || height > maxDIBDimension ||
		int64(width)*int64(height) > maxDIBPixels {
		return nil, errInvalidDIB
	}
	switch bpp {
	case 1, 4, 8, 16, 24, 32:
	default:
		return nil, errInvalidDIB
	}

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	stride := ((width*bpp + 31) / 32) * 4
	for y := 0; y < height; y++ {
		srcRow := y
		if !topDown {
			srcRow = height - 1 - y
		}
		rowOff := offset + srcRow*stride
		x := 0
		if rowOff < len(dib) {
			row := dib[rowOff:]
			for ; x < width; x++ {
				px, ok := dibPixel(row, x, bpp, rMask, gMask, bMask, aMask, palette)
				if !ok {
					break
				}
				img.SetNRGBA(x, y, px)
			}
		}
		// A payload that ends mid-row or early (Windows' CF_DIB can come up a
		// few bytes short) leaves opaque black rather than a transparent hole.
		for ; x < width; x++ {
			img.SetNRGBA(x, y, color.NRGBA{A: 0xff})
		}
	}
	return img, nil
}

// repeatedMaskTable reports how many bytes at dib[off:] repeat the header's
// color masks, or 0 when they do not. Windows' clipboard writers put the
// masks there even though the header already has them.
//
// The test is the mask values themselves, so a writer that does not repeat
// them is only misread if its first three pixels are exactly the three mask
// words in order (for the canonical 8888 masks: pure red, green, blue with a
// zero alpha byte), and then only those three pixels shift.
func repeatedMaskTable(dib []byte, off int, r, g, b, a uint32) int {
	if off+12 > len(dib) {
		return 0
	}
	if binary.LittleEndian.Uint32(dib[off:off+4]) != r ||
		binary.LittleEndian.Uint32(dib[off+4:off+8]) != g ||
		binary.LittleEndian.Uint32(dib[off+8:off+12]) != b {
		return 0
	}
	if a != 0 && off+16 <= len(dib) && binary.LittleEndian.Uint32(dib[off+12:off+16]) == a {
		return 16
	}
	return 12
}

// dibPixel reads pixel x of one DIB row. ok is false when the row is too
// short; the caller leaves the rest of the row black.
func dibPixel(row []byte, x, bpp int, rMask, gMask, bMask, aMask uint32, palette []color.NRGBA) (color.NRGBA, bool) {
	switch bpp {
	case 1, 4, 8:
		byteIndex := (x * bpp) / 8
		if byteIndex >= len(row) {
			return color.NRGBA{}, false
		}
		var index int
		switch bpp {
		case 8:
			index = int(row[byteIndex])
		case 4:
			if x%2 == 0 {
				index = int(row[byteIndex] >> 4)
			} else {
				index = int(row[byteIndex] & 0x0f)
			}
		case 1:
			index = int(row[byteIndex]>>(7-uint(x%8))) & 1
		}
		if index >= len(palette) {
			return color.NRGBA{0, 0, 0, 0xff}, true
		}
		return palette[index], true
	case 16:
		i := x * 2
		if i+2 > len(row) {
			return color.NRGBA{}, false
		}
		v := uint32(binary.LittleEndian.Uint16(row[i : i+2]))
		return color.NRGBA{
			R: maskChannel(v, rMask),
			G: maskChannel(v, gMask),
			B: maskChannel(v, bMask),
			A: alphaChannel(v, aMask),
		}, true
	case 24:
		i := x * 3
		if i+3 > len(row) {
			return color.NRGBA{}, false
		}
		return color.NRGBA{R: row[i+2], G: row[i+1], B: row[i], A: 0xff}, true
	case 32:
		i := x * 4
		if i+4 > len(row) {
			return color.NRGBA{}, false
		}
		v := binary.LittleEndian.Uint32(row[i : i+4])
		return color.NRGBA{
			R: maskChannel(v, rMask),
			G: maskChannel(v, gMask),
			B: maskChannel(v, bMask),
			A: alphaChannel(v, aMask),
		}, true
	}
	return color.NRGBA{}, false
}

// maskChannel extracts a color channel and scales it to 8 bits.
func maskChannel(v, mask uint32) uint8 {
	if mask == 0 {
		return 0
	}
	shift := bits.TrailingZeros32(mask)
	span := mask >> shift
	if span == 0 {
		return 0
	}
	return uint8(((v & mask) >> shift) * 0xff / span)
}

// alphaChannel is maskChannel with the "no alpha mask means opaque" rule:
// a 32 bpp BI_BITFIELDS DIB without an alpha mask stores junk in the fourth
// byte, and a BI_RGB 32 bpp DIB leaves it undefined.
func alphaChannel(v, mask uint32) uint8 {
	if mask == 0 {
		return 0xff
	}
	return maskChannel(v, mask)
}
