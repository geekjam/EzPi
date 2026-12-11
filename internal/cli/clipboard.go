package cli

import "unicode/utf16"

// clipboardUTF16 encodes text as NUL-terminated UTF-16 code units, the shape
// the Windows CF_UNICODETEXT clipboard format expects. Encoding in-process
// keeps CJK and emoji intact: piping UTF-8 into clip.exe lets the console code
// page reinterpret the bytes and mangles non-ASCII text.
func clipboardUTF16(text string) []uint16 {
	units := utf16.Encode([]rune(text))
	return append(units, 0)
}
