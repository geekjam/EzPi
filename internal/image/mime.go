// Package image sniffs, normalizes and resizes images before they are sent to
// a model as image content blocks. It is the single place that decides what a
// provider accepts inline (png, jpeg, gif, webp) and how large an image may
// be, mirroring pi's utils/mime.ts and utils/image-resize-core.ts (task 041).
package image

import (
	"bytes"
	"encoding/binary"
)

// MIME types ezpi understands.
const (
	MimePNG  = "image/png"
	MimeJPEG = "image/jpeg"
	MimeGIF  = "image/gif"
	MimeWebP = "image/webp"
	MimeBMP  = "image/bmp"
)

// sniffLimit is how many leading bytes Sniff inspects. Every magic number and
// the BMP headers Sniff validates live within the first 30 bytes; 4100 matches
// pi's window and leaves room to walk the leading PNG chunks for acTL.
const sniffLimit = 4100

var pngSignature = []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}

// Sniff identifies an image by its magic number and returns its MIME type, or
// "" when the bytes are not a supported image. It mirrors pi's detectMimeType:
//
//   - JPEG: FF D8 FF and a fourth byte other than F7 (F7 marks JPEG-LS).
//   - PNG: the 8-byte signature, an IHDR first chunk and no acTL chunk (APNG
//     animations are rejected: providers do not decode them).
//   - GIF: GIF87a or GIF89a.
//   - WebP: RIFF....WEBP.
//   - BMP: "BM" with a consistent header (declared size, pixel offset, DIB
//     header size 12 or 40..124, one plane, a known bits-per-pixel).
func Sniff(data []byte) string {
	if len(data) > sniffLimit {
		data = data[:sniffLimit]
	}
	if len(data) < 4 {
		return ""
	}
	if data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff && data[3] != 0xf7 {
		return MimeJPEG
	}
	if len(data) >= 16 && bytes.Equal(data[:8], pngSignature) {
		if string(data[12:16]) != "IHDR" {
			return ""
		}
		if hasAPNGChunk(data) {
			return ""
		}
		return MimePNG
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return MimeGIF
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return MimeWebP
	}
	if isBMP(data) {
		return MimeBMP
	}
	return ""
}

// hasAPNGChunk walks the leading PNG chunks looking for acTL, the animation
// control chunk that marks an APNG. Chunks past the sniff window are invisible;
// a real APNG places acTL right after the IHDR.
func hasAPNGChunk(data []byte) bool {
	for offset := 8; offset+8 <= len(data); {
		length := int(binary.BigEndian.Uint32(data[offset:]))
		kind := string(data[offset+4 : offset+8])
		if kind == "acTL" {
			return true
		}
		// length is a uint32; guard the conversion and the negative/overflow
		// case a hostile file could produce.
		if length < 0 || length > len(data) {
			return false
		}
		next := offset + 12 + length
		if next <= offset {
			return false
		}
		offset = next
	}
	return false
}

// isBMP validates a Windows bitmap header the way pi's detectMimeType does: a
// bare "BM" is not enough, the declared sizes and DIB header fields must be
// self-consistent so a text file starting with "BM" is not taken for an image.
func isBMP(data []byte) bool {
	if len(data) < 26 || data[0] != 'B' || data[1] != 'M' {
		return false
	}
	fileSize := binary.LittleEndian.Uint32(data[2:6])
	pixelOffset := binary.LittleEndian.Uint32(data[10:14])
	dibSize := binary.LittleEndian.Uint32(data[14:18])
	if dibSize != 12 && (dibSize < 40 || dibSize > 124) {
		return false
	}
	if fileSize < 14+dibSize || pixelOffset < 14+dibSize || pixelOffset > fileSize {
		return false
	}
	var width, height int32
	var planes, bpp uint16
	if dibSize == 12 {
		width = int32(int16(binary.LittleEndian.Uint16(data[18:20])))
		height = int32(int16(binary.LittleEndian.Uint16(data[20:22])))
		planes = binary.LittleEndian.Uint16(data[22:24])
		bpp = binary.LittleEndian.Uint16(data[24:26])
	} else {
		if len(data) < 30 {
			return false
		}
		width = int32(binary.LittleEndian.Uint32(data[18:22]))
		height = int32(binary.LittleEndian.Uint32(data[22:26]))
		planes = binary.LittleEndian.Uint16(data[26:28])
		bpp = binary.LittleEndian.Uint16(data[28:30])
	}
	if width == 0 || height == 0 {
		return false
	}
	if planes != 1 {
		return false
	}
	switch bpp {
	case 1, 4, 8, 16, 24, 32:
		return true
	default:
		return false
	}
}
