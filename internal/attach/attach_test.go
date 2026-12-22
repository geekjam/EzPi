package attach

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	imgpkg "github.com/geekjam/ezpi/internal/image"
)

func writeFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 0x40, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// bmpBytes encodes a small 2x2 24-bit BMP. image.Sniff accepts it and
// image.Process converts it to PNG.
func bmpBytes(t *testing.T) []byte {
	t.Helper()
	const w, h = 2, 2
	rowSize := (w*3 + 3) &^ 3
	pixelBytes := rowSize * h
	buf := make([]byte, 0, 54+pixelBytes)
	put32 := func(v uint32) {
		buf = append(buf, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	}
	put16 := func(v uint16) { buf = append(buf, byte(v), byte(v>>8)) }
	buf = append(buf, 'B', 'M')
	put32(uint32(54 + pixelBytes)) // file size
	put32(0)                       // reserved
	put32(54)                      // pixel offset
	put32(40)                      // DIB header size
	put32(w)
	put32(h)
	put16(1)  // planes
	put16(24) // bpp
	put32(0)  // compression: BI_RGB
	put32(uint32(pixelBytes))
	put32(2835) // x pixels per meter
	put32(2835)
	put32(0) // palette
	put32(0) // important colors
	for i := 0; i < pixelBytes; i++ {
		buf = append(buf, 0x40)
	}
	return buf
}

func defaultOptions(dir string) Options {
	opts := imgpkg.DefaultOptions()
	return Options{Cwd: dir, Image: opts}
}

func TestParseTextFile(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "note.txt", []byte("hello attach\n"))
	got, err := Parse("read @"+path+" please", defaultOptions(dir))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := "read <file name=\"" + path + "\">\nhello attach\n\n</file> please"
	if got.Text != want {
		t.Errorf("text = %q\nwant %q", got.Text, want)
	}
	if len(got.Images) != 0 {
		t.Errorf("images = %+v", got.Images)
	}
	if strings.Contains(got.Text, "@"+path) {
		t.Errorf("token was not removed: %q", got.Text)
	}
}

func TestParseImageFile(t *testing.T) {
	dir := t.TempDir()
	data := pngBytes(t, 8, 8)
	path := writeFile(t, dir, "shot.png", data)
	got, err := Parse("look @"+path, defaultOptions(dir))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got.Images) != 1 {
		t.Fatalf("images = %+v", got.Images)
	}
	if got.Images[0].MimeType != "image/png" {
		t.Errorf("mime = %q", got.Images[0].MimeType)
	}
	decoded, err := base64.StdEncoding.DecodeString(got.Images[0].Data)
	if err != nil || !bytes.Equal(decoded, data) {
		t.Errorf("image bytes changed: %v", err)
	}
	if got.Text != "look <file name=\""+path+"\"></file>" {
		t.Errorf("text = %q", got.Text)
	}
}

func TestParseResizedImageCarriesHint(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "wide.png", pngBytes(t, 2600, 10))
	got, err := Parse("@"+path, defaultOptions(dir))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got.Images) != 1 {
		t.Fatalf("images = %+v", got.Images)
	}
	if !strings.Contains(got.Text, "<file name=\""+path+"\">\n[Image: original 2600x10") {
		t.Errorf("text = %q", got.Text)
	}
	if !strings.Contains(got.Text, "</file>") {
		t.Errorf("text = %q", got.Text)
	}
}

func TestParseOmittedImage(t *testing.T) {
	dir := t.TempDir()
	// An image whose bytes are not decodable: the header says PNG but the
	// pixels are garbage, so Process fails and the block carries the notice.
	broken := append([]byte{}, pngBytes(t, 4, 4)[:20]...)
	path := writeFile(t, dir, "broken.png", broken)
	got, err := Parse("@"+path, defaultOptions(dir))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got.Images) != 0 {
		t.Errorf("images = %+v", got.Images)
	}
	if got.Text != "<file name=\""+path+"\">"+imgpkg.OmittedConvertText+"</file>" {
		t.Errorf("text = %q", got.Text)
	}
}

func TestParseMissingFile(t *testing.T) {
	dir := t.TempDir()
	_, err := Parse("look @missing.png", defaultOptions(dir))
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	abs := filepath.Join(dir, "missing.png")
	if !strings.Contains(err.Error(), "file not found: "+abs) {
		t.Errorf("err = %q", err.Error())
	}
}

func TestParseBinaryFileRejected(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "bin.dat", []byte{0x00, 0x01, 0x02, 0xff})
	_, err := Parse("@"+path, defaultOptions(dir))
	if err == nil || !strings.Contains(err.Error(), "not a text or image file: "+path) {
		t.Fatalf("err = %v", err)
	}
}

func TestParseEmptyFileKeepsToken(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "empty.txt", nil)
	text := "before @" + path + " after"
	got, err := Parse(text, defaultOptions(dir))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Text != text || len(got.Images) != 0 {
		t.Errorf("result = %+v", got)
	}
}

func TestParseQuotedPaths(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "with space.txt", []byte("body"))
	abs := path
	for _, quote := range []string{`@"`, `@'`} {
		closing := `"`
		if strings.HasSuffix(quote, "'") {
			closing = `'`
		}
		text := "read " + quote + abs + closing + " end"
		got, err := Parse(text, defaultOptions(dir))
		if err != nil {
			t.Fatalf("Parse(%s): %v", quote, err)
		}
		if !strings.Contains(got.Text, "<file name=\""+abs+"\">\nbody\n</file>") {
			t.Errorf("text = %q", got.Text)
		}
		if strings.Contains(got.Text, "@") {
			t.Errorf("token left in text: %q", got.Text)
		}
	}
}

func TestParseUnclosedQuoteIsPlainText(t *testing.T) {
	dir := t.TempDir()
	text := `look @"unterminated`
	got, err := Parse(text, defaultOptions(dir))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Text != text {
		t.Errorf("text = %q", got.Text)
	}
}

func TestParseDoesNotExpandMidWordAt(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "x.txt", []byte("x"))
	cases := []string{"mail me at a@b.com", "foo@bar", "trailing@", "@"}
	for _, text := range cases {
		got, err := Parse(text, defaultOptions(dir))
		if err != nil {
			t.Fatalf("Parse(%q): %v", text, err)
		}
		if got.Text != text || len(got.Images) != 0 {
			t.Errorf("Parse(%q) = %+v, want unchanged", text, got)
		}
	}
}

func TestParseRelativePathAndMultipleTokens(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.txt", []byte("A"))
	writeFile(t, dir, "b.png", pngBytes(t, 4, 4))
	got, err := Parse("first @a.txt then @b.png done", defaultOptions(dir))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got.Images) != 1 || got.Images[0].MimeType != "image/png" {
		t.Errorf("images = %+v", got.Images)
	}
	absA := filepath.Join(dir, "a.txt")
	absB := filepath.Join(dir, "b.png")
	want := "first <file name=\"" + absA + "\">\nA\n</file> then <file name=\"" + absB + "\"></file> done"
	if got.Text != want {
		t.Errorf("text = %q\nwant %q", got.Text, want)
	}
}

func TestParseNoTokens(t *testing.T) {
	got, err := Parse("just text", Options{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Text != "just text" || len(got.Images) != 0 {
		t.Errorf("result = %+v", got)
	}
}

func TestParseDuplicateTokens(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "same.png", pngBytes(t, 4, 4))
	got, err := Parse("@"+path+" and @"+path, defaultOptions(dir))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got.Images) != 2 {
		t.Errorf("images = %d, want 2 (one per token)", len(got.Images))
	}
}

func TestImagesSinglePNG(t *testing.T) {
	dir := t.TempDir()
	data := pngBytes(t, 8, 8)
	path := writeFile(t, dir, "shot.png", data)
	got, err := Images([]string{path}, defaultOptions(dir))
	if err != nil {
		t.Fatalf("Images: %v", err)
	}
	if len(got.Images) != 1 || got.Images[0].MimeType != "image/png" {
		t.Fatalf("images = %+v", got.Images)
	}
	if got.Text != "<file name=\""+path+"\"></file>" {
		t.Errorf("text = %q", got.Text)
	}
}

func TestImagesEmptyPaths(t *testing.T) {
	got, err := Images(nil, defaultOptions(t.TempDir()))
	if err != nil || got.Text != "" || len(got.Images) != 0 {
		t.Fatalf("Images(nil) = %+v, %v", got, err)
	}
}

func TestImagesMultipleKeepOrderAndResolveRelative(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.png", pngBytes(t, 4, 4))
	writeFile(t, dir, "b.png", pngBytes(t, 6, 6))
	got, err := Images([]string{"a.png", "b.png"}, defaultOptions(dir))
	if err != nil {
		t.Fatalf("Images: %v", err)
	}
	if len(got.Images) != 2 {
		t.Fatalf("images = %+v", got.Images)
	}
	a, _ := base64.StdEncoding.DecodeString(got.Images[0].Data)
	b, _ := base64.StdEncoding.DecodeString(got.Images[1].Data)
	if !bytes.Equal(a, pngBytes(t, 4, 4)) || !bytes.Equal(b, pngBytes(t, 6, 6)) {
		t.Error("image order does not match the argument order")
	}
	aAbs := filepath.Join(dir, "a.png")
	bAbs := filepath.Join(dir, "b.png")
	lines := strings.Split(got.Text, "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "<file name=\""+aAbs+"\"") ||
		!strings.HasPrefix(lines[1], "<file name=\""+bAbs+"\"") {
		t.Errorf("text = %q", got.Text)
	}
}

func TestImagesErrors(t *testing.T) {
	dir := t.TempDir()
	text := writeFile(t, dir, "note.txt", []byte("plain text\n"))
	empty := writeFile(t, dir, "empty.png", nil)
	missing := filepath.Join(dir, "nope.png")

	cases := []struct {
		name string
		path string
		want error
		msg  string
	}{
		{"missing", missing, ErrNotFound, "file not found: " + missing},
		{"directory", dir, nil, "not an image file: " + dir},
		{"text", text, nil, "not an image file: " + text},
		{"empty", empty, nil, "not an image file: " + empty},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Images([]string{tc.path}, defaultOptions(dir))
			if err == nil {
				t.Fatal("err = nil")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if err.Error() != tc.msg {
				t.Errorf("err = %q, want %q", err, tc.msg)
			}
		})
	}
}

func TestImagesBMPConvertedAndHinted(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "shot.bmp", bmpBytes(t))
	got, err := Images([]string{path}, defaultOptions(dir))
	if err != nil {
		t.Fatalf("Images: %v", err)
	}
	if len(got.Images) != 1 || got.Images[0].MimeType != "image/png" {
		t.Fatalf("images = %+v", got.Images)
	}
	if !strings.Contains(got.Text, "[Image converted from image/bmp to image/png.]") ||
		!strings.HasPrefix(got.Text, "<file name=\""+path+"\">\n") {
		t.Errorf("text = %q", got.Text)
	}
}

func TestImagesOmittedResize(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "wide.png", pngBytes(t, 400, 400))
	opts := defaultOptions(dir)
	opts.Image.MaxBytes = 50 // too small for even a 1x1 PNG: the resize loop fails
	got, err := Images([]string{path}, opts)
	if err != nil {
		t.Fatalf("Images: %v", err)
	}
	if len(got.Images) != 0 {
		t.Errorf("images = %+v", got.Images)
	}
	if got.Text != "<file name=\""+path+"\">"+imgpkg.OmittedResizeText+"</file>" {
		t.Errorf("text = %q", got.Text)
	}
}

func TestImagesUnconvertibleIsOmittedNotError(t *testing.T) {
	dir := t.TempDir()
	broken := append([]byte{}, pngBytes(t, 4, 4)[:20]...)
	path := writeFile(t, dir, "broken.png", broken)
	got, err := Images([]string{path}, defaultOptions(dir))
	if err != nil {
		t.Fatalf("Images: %v", err)
	}
	if len(got.Images) != 0 {
		t.Errorf("images = %+v", got.Images)
	}
	if got.Text != "<file name=\""+path+"\">"+imgpkg.OmittedConvertText+"</file>" {
		t.Errorf("text = %q", got.Text)
	}
}
