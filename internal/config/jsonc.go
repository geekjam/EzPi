// Package config reads and writes the pi agent configuration files under the
// agent directory (settings.json, models.json, auth.json, mcp.json,
// trust.json, keybindings.json) plus ezpi's own ezpi.json.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

// StripJSONC removes // line comments and trailing commas from JSONC input.
//
// The algorithm mirrors pi's stripJsonComments exactly (Standards.md §3.1): it
// is a two pass, regex-equivalent scan that never touches string literal
// contents. Block comments are deliberately left in place so that parsing them
// fails the same way pi's parser does. A leading UTF-8 BOM is removed.
//
// Newlines are preserved, so byte offsets still map to the original line
// numbers of the input file.
func StripJSONC(input []byte) []byte {
	input = stripBOM(input)

	// Pass 1: drop // comments, keep string literals and newlines.
	pass1 := make([]byte, 0, len(input))
	for i := 0; i < len(input); {
		switch {
		case input[i] == '"':
			if end, ok := scanStringLiteral(input, i); ok {
				pass1 = append(pass1, input[i:end]...)
				i = end
				continue
			}
			// Unterminated literal: pi's regex does not match it either, so
			// the quote is copied verbatim and scanning continues.
			pass1 = append(pass1, input[i])
			i++
		case input[i] == '/' && i+1 < len(input) && input[i+1] == '/':
			i += 2
			for i < len(input) && input[i] != '\n' {
				i++
			}
		default:
			pass1 = append(pass1, input[i])
			i++
		}
	}

	// Pass 2: drop a comma when only whitespace separates it from a closing
	// brace or bracket.
	pass2 := make([]byte, 0, len(pass1))
	for i := 0; i < len(pass1); {
		switch {
		case pass1[i] == '"':
			if end, ok := scanStringLiteral(pass1, i); ok {
				pass2 = append(pass2, pass1[i:end]...)
				i = end
				continue
			}
			pass2 = append(pass2, pass1[i])
			i++
		case pass1[i] == ',':
			j := i + 1
			for j < len(pass1) {
				space, size := jsonSpace(pass1, j)
				if !space {
					break
				}
				j += size
			}
			if j < len(pass1) && (pass1[j] == '}' || pass1[j] == ']') {
				i++ // drop the comma; the whitespace is copied on later laps
				continue
			}
			pass2 = append(pass2, pass1[i])
			i++
		default:
			pass2 = append(pass2, pass1[i])
			i++
		}
	}
	return pass2
}

// UnmarshalJSONC decodes JSONC data into v. Numbers are kept as json.Number so
// that integers written by the user round-trip without precision loss, and
// syntax errors are reported with a 1-based line and column of the input.
func UnmarshalJSONC(data []byte, v any) error {
	clean := StripJSONC(data)

	dec := json.NewDecoder(bytes.NewReader(clean))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return jsonPositionError(err, clean)
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("unexpected data after top-level value")
		}
		return jsonPositionError(err, clean)
	}
	return nil
}

// stripBOM removes a leading UTF-8 byte order mark, like pi's stripBom.
func stripBOM(b []byte) []byte {
	return bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
}

// scanStringLiteral reports the exclusive end offset of the JSON string
// literal starting at i. It follows the "string" alternative of pi's regex:
// a backslash consumes the next character, and a raw line terminator after a
// backslash (or EOF before the closing quote) means the literal is unmatched.
func scanStringLiteral(b []byte, i int) (int, bool) {
	j := i + 1
	for j < len(b) {
		switch b[j] {
		case '\\':
			if j+1 >= len(b) {
				return 0, false
			}
			if b[j+1] == '\n' || b[j+1] == '\r' {
				return 0, false
			}
			j += 2
		case '"':
			return j + 1, true
		default:
			j++
		}
	}
	return 0, false
}

// jsonSpace reports whether the UTF-8 sequence at b[i:] is whitespace in the
// sense of JavaScript's \s, which is what pi's trailing-comma regex uses.
func jsonSpace(b []byte, i int) (bool, int) {
	r, size := utf8.DecodeRune(b[i:])
	if r == utf8.RuneError && size <= 1 {
		return false, 1
	}
	switch r {
	case ' ', '\t', '\n', '\r', '\v', '\f',
		'\u00a0', '\ufeff', '\u1680', '\u2028', '\u2029', '\u202f', '\u205f', '\u3000':
		return true, size
	}
	if r >= '\u2000' && r <= '\u200a' {
		return true, size
	}
	return false, size
}

// jsonPositionError annotates a JSON error with the line and column in the
// JSONC input. Comment stripping preserves newlines, so offsets stay valid.
func jsonPositionError(err error, clean []byte) error {
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		line, col := lineColumn(clean, syntaxErr.Offset)
		return fmt.Errorf("%v (line %d, column %d)", syntaxErr, line, col)
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		line, col := lineColumn(clean, typeErr.Offset)
		return fmt.Errorf("%v (line %d, column %d)", typeErr, line, col)
	}
	return err
}

// lineColumn converts a 1-based byte offset into a 1-based line and column.
func lineColumn(b []byte, offset int64) (line, col int) {
	line, col = 1, 1
	limit := offset - 1
	if limit > int64(len(b)) {
		limit = int64(len(b))
	}
	for i := int64(0); i < limit; i++ {
		if b[i] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}
