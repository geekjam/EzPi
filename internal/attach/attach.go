// Package attach expands the @path tokens of a prompt into file content and
// image attachments (task 041). It follows pi's CLI file processor: an image
// becomes an image attachment plus a <file> block carrying the resize hints,
// a text file is inlined inside a <file> block, and the token itself leaves
// the text so the model does not echo the path.
package attach

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/image"
)

// ErrNotFound marks a token whose path does not exist. Callers compare with
// errors.Is to report "file not found: <abs>" (exit code 1 in the CLI).
var ErrNotFound = errors.New("file not found")

// Options configures Parse.
type Options struct {
	// Cwd resolves relative paths; empty means the process working directory.
	Cwd string
	// Image holds the internal/image options (settings.images.*).
	Image image.Options
}

// Result is the expanded prompt: the text with the tokens replaced and the
// images collected in token order.
type Result struct {
	Text   string
	Images []agent.Image
}

// token is one @path occurrence in the prompt: its byte span and the path it
// names (without quotes).
type token struct {
	start int
	end   int
	path  string
}

// Parse expands every @path token in text. A token is recognized only at the
// start of the string or after whitespace, so an email address (a@b.com) or a
// mid-word @ stays plain text. @"..." and @'...' quote paths that contain
// spaces; a quoted token without its closing quote is plain text too.
//
// Files are resolved against Options.Cwd without tilde expansion. A missing
// path is an error (errors.Is(err, ErrNotFound)); a 0-byte file keeps its token
// as it is (pi behavior); a binary file that is not an image is an error.
func Parse(text string, opts Options) (Result, error) {
	tokens := scanTokens(text)
	if len(tokens) == 0 {
		return Result{Text: text}, nil
	}
	cwd := opts.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	var out strings.Builder
	last := 0
	var images []agent.Image
	for _, tok := range tokens {
		abs := tok.path
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, abs)
		}
		abs = filepath.Clean(abs)

		info, err := os.Stat(abs)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %s", ErrNotFound, abs)
		}
		if info.IsDir() {
			return Result{}, fmt.Errorf("not a text or image file: %s", abs)
		}
		if info.Size() == 0 {
			// pi skips empty files and leaves the token untouched.
			continue
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %s", ErrNotFound, abs)
		}

		var replacement string
		if mime := image.Sniff(data); mime != "" {
			var img *agent.Image
			img, replacement = processImage(abs, data, mime, opts.Image)
			if img != nil {
				images = append(images, *img)
			}
		} else {
			if !isText(data) {
				return Result{}, fmt.Errorf("not a text or image file: %s", abs)
			}
			replacement = fileBlock(abs, string(data), true)
		}

		out.WriteString(text[last:tok.start])
		out.WriteString(replacement)
		last = tok.end
	}
	out.WriteString(text[last:])
	return Result{Text: out.String(), Images: images}, nil
}

// Images loads the files named by -i/--image. Every path must be an image
// file: the type comes from the magic bytes (image.Sniff), never the
// extension. Each image goes through the same image.Process as an @path
// image, so Result.Text carries one <file> block per path (resize and
// conversion hints, or the omission notice when processing fails) and
// Result.Images the attachments, both in argument order.
//
// A missing path wraps ErrNotFound; a directory, an empty file, or a file
// that is not an image is an error, so the prompt is never sent with the
// wrong attachment. With no paths the zero Result is returned.
func Images(paths []string, opts Options) (Result, error) {
	if len(paths) == 0 {
		return Result{}, nil
	}
	cwd := opts.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	var blocks []string
	var images []agent.Image
	for _, path := range paths {
		abs := path
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, abs)
		}
		abs = filepath.Clean(abs)

		info, err := os.Stat(abs)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %s", ErrNotFound, abs)
		}
		if info.IsDir() || info.Size() == 0 {
			return Result{}, fmt.Errorf("not an image file: %s", abs)
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %s", ErrNotFound, abs)
		}
		mime := image.Sniff(data)
		if mime == "" {
			return Result{}, fmt.Errorf("not an image file: %s", abs)
		}
		img, block := processImage(abs, data, mime, opts.Image)
		if img != nil {
			images = append(images, *img)
		}
		blocks = append(blocks, block)
	}
	return Result{Text: strings.Join(blocks, "\n"), Images: images}, nil
}

// processImage turns one sniffed image into an attachment and its <file>
// block. A processing failure (unconvertible, or impossible to resize below
// the inline limit) yields no attachment and the omission notice as the block
// body, matching how @path reports the same failure.
func processImage(abs string, data []byte, mime string, opts image.Options) (*agent.Image, string) {
	prepared, err := image.Process(data, mime, opts)
	if err != nil {
		return nil, fileBlock(abs, image.OmittedText(err), false)
	}
	img := agent.Image{
		Data:     base64.StdEncoding.EncodeToString(prepared.Data),
		MimeType: prepared.MimeType,
	}
	if len(prepared.Hints) > 0 {
		return &img, fileBlock(abs, strings.Join(prepared.Hints, "\n"), true)
	}
	return &img, fileBlock(abs, "", false)
}

// fileBlock renders a <file> block. With newline the body sits on its own
// lines (the pi image hint and text shapes); without it the body sits right
// after the opening tag (an omitted-image notice).
func fileBlock(abs, body string, newline bool) string {
	if newline {
		return fmt.Sprintf("<file name=\"%s\">\n%s\n</file>", abs, body)
	}
	return fmt.Sprintf("<file name=\"%s\">%s</file>", abs, body)
}

// isText reports whether data looks like UTF-8 text: no NUL byte and valid
// UTF-8 once invalid sequences are repaired (a lone 0xFF is far more likely to
// be a binary file than text).
func isText(data []byte) bool {
	if strings.IndexByte(string(data), 0) >= 0 {
		return false
	}
	return utf8.Valid(data)
}

// scanTokens finds the @path tokens of text.
func scanTokens(text string) []token {
	var tokens []token
	i := 0
	for i < len(text) {
		if text[i] != '@' || (i > 0 && !isSpaceBefore(text, i)) {
			i++
			continue
		}
		start := i
		rest := text[i+1:]
		if rest == "" {
			break
		}
		if rest[0] == '"' || rest[0] == '\'' {
			quote := rest[0]
			end := strings.IndexByte(rest[1:], quote)
			if end < 0 {
				// No closing quote: plain text, keep scanning past the @.
				i++
				continue
			}
			path := rest[1 : 1+end]
			if path == "" {
				i++
				continue
			}
			tokens = append(tokens, token{start: start, end: i + 1 + 1 + end + 1, path: path})
			i = i + 1 + 1 + end + 1
			continue
		}
		j := 1
		for j < len(rest) && !unicode.IsSpace(rune(rest[j])) {
			j++
		}
		path := rest[:j]
		if path == "" {
			i++
			continue
		}
		tokens = append(tokens, token{start: start, end: i + 1 + j, path: path})
		i = i + 1 + j
	}
	return tokens
}

// isSpaceBefore reports whether the byte before index i ends a whitespace
// rune (a multi-byte UTF-8 space such as U+3000 is a whitespace rune too).
func isSpaceBefore(text string, i int) bool {
	r, _ := utf8.DecodeLastRuneInString(text[:i])
	return unicode.IsSpace(r)
}
