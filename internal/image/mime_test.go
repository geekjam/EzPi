package image

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// minimalPNG builds a tiny valid PNG header (signature + IHDR chunk).
func minimalPNG() []byte {
	var buf bytes.Buffer
	buf.Write(pngSignature)
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], 16)
	binary.BigEndian.PutUint32(ihdr[4:8], 16)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // color type RGB
	buf.Write(chunk("IHDR", ihdr))
	return buf.Bytes()
}

func chunk(kind string, data []byte) []byte {
	var buf bytes.Buffer
	length := make([]byte, 4)
	binary.BigEndian.PutUint32(length, uint32(len(data)))
	buf.Write(length)
	buf.WriteString(kind)
	buf.Write(data)
	buf.Write([]byte{0, 0, 0, 0}) // CRC placeholder; Sniff never checks it
	return buf.Bytes()
}

func minimalBMP(bpp uint16, dibSize uint32) []byte {
	header := 14 + int(dibSize)
	pixels := 16
	buf := make([]byte, header+pixels)
	buf[0], buf[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(buf[2:6], uint32(len(buf)))
	binary.LittleEndian.PutUint32(buf[10:14], uint32(header))
	binary.LittleEndian.PutUint32(buf[14:18], dibSize)
	if dibSize == 12 {
		binary.LittleEndian.PutUint16(buf[18:20], 4)
		binary.LittleEndian.PutUint16(buf[20:22], 4)
		binary.LittleEndian.PutUint16(buf[22:24], 1)
		binary.LittleEndian.PutUint16(buf[24:26], bpp)
	} else {
		binary.LittleEndian.PutUint32(buf[18:22], 4)
		binary.LittleEndian.PutUint32(buf[22:26], 4)
		binary.LittleEndian.PutUint16(buf[26:28], 1)
		binary.LittleEndian.PutUint16(buf[28:30], bpp)
	}
	return buf
}

func TestSniff(t *testing.T) {
	apng := append(minimalPNG(), chunk("acTL", make([]byte, 8))...)
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"empty", nil, ""},
		{"short", []byte{0xff, 0xd8}, ""},
		{"jpeg", []byte{0xff, 0xd8, 0xff, 0xe0, 0, 0}, MimeJPEG},
		{"jpeg-ls is not jpeg", []byte{0xff, 0xd8, 0xff, 0xf7, 0, 0}, ""},
		{"png", minimalPNG(), MimePNG},
		{"png without ihdr", append(append([]byte{}, pngSignature...), chunk("IDAT", []byte{1, 2})...), ""},
		{"apng rejected", apng, ""},
		{"gif87a", []byte("GIF87a...."), MimeGIF},
		{"gif89a", []byte("GIF89a...."), MimeGIF},
		{"webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), MimeWebP},
		{"bmp 24bpp", minimalBMP(24, 40), MimeBMP},
		{"bmp core header", minimalBMP(8, 12), MimeBMP},
		{"bmp bad bpp", minimalBMP(7, 40), ""},
		{"bmp bad planes", func() []byte {
			b := minimalBMP(24, 40)
			binary.LittleEndian.PutUint16(b[26:28], 2)
			return b
		}(), ""},
		{"bmp bad dib size", func() []byte {
			b := minimalBMP(24, 40)
			binary.LittleEndian.PutUint32(b[14:18], 20)
			return b
		}(), ""},
		{"bmp pixel offset beyond file", func() []byte {
			b := minimalBMP(24, 40)
			binary.LittleEndian.PutUint32(b[10:14], uint32(len(b)+1))
			return b
		}(), ""},
		{"text starting with BM", []byte("BM is not a bitmap file at all, just prose"), ""},
		{"text", []byte("hello world"), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Sniff(tc.data); got != tc.want {
				t.Errorf("Sniff() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSniffIgnoresBytesPastWindow(t *testing.T) {
	data := append(minimalPNG(), make([]byte, sniffLimit)...)
	data = append(data, chunk("acTL", make([]byte, 8))...)
	if got := Sniff(data); got != MimePNG {
		t.Errorf("Sniff() = %q, want %q (acTL past the sniff window)", got, MimePNG)
	}
}
