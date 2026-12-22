package image

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"math"

	_ "golang.org/x/image/bmp" // registers the BMP decoder for image.Decode
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // registers the WebP decoder for image.Decode
)

// Limits and defaults shared with pi (utils/image-resize-core.ts): a model
// accepts images up to 2000x2000 and an inline payload up to 4.5 MiB of base64.
const (
	DefaultMaxWidth  = 2000
	DefaultMaxHeight = 2000
	DefaultMaxBytes  = 4718592 // 4.5 MiB = 4.5 * 1024 * 1024
	DefaultQuality   = 80
)

// Omission texts the agent and @path expansion put in place of an image that
// could not be prepared. They match pi's wording so the model sees the same
// context from both clients.
const (
	OmittedConvertText = "[Image omitted: could not be converted to a supported inline image format.]"
	OmittedResizeText  = "[Image omitted: could not be resized below the inline image size limit.]"
)

// Errors reported by Process when an image cannot be prepared. Callers turn
// them into OmittedText.
var (
	ErrConvert = errors.New("image: could not be converted to a supported inline image format")
	ErrResize  = errors.New("image: could not be resized below the inline image size limit")
)

// Options controls Process.
type Options struct {
	// AutoResize enables the dimension and payload checks. False keeps the
	// bytes as they are and only normalizes the format (matching pi's
	// images.autoResize = false): a non png/jpeg/gif/webp image is re-encoded
	// as PNG, everything else passes through untouched.
	AutoResize bool
	// MaxWidth and MaxHeight bound the displayed dimensions (default 2000).
	MaxWidth  int
	MaxHeight int
	// MaxBytes bounds the base64 length of the inline payload (default 4.5
	// MiB); it measures the encoded length, the same quantity pi checks.
	MaxBytes int
	// JPEGQuality is the first quality tried when an image has to be
	// re-encoded as JPEG (default 80).
	JPEGQuality int
}

// DefaultOptions returns the pi defaults: auto-resize on, 2000x2000, 4.5 MiB
// of base64, JPEG quality 80.
func DefaultOptions() Options {
	return Options{
		AutoResize:  true,
		MaxWidth:    DefaultMaxWidth,
		MaxHeight:   DefaultMaxHeight,
		MaxBytes:    DefaultMaxBytes,
		JPEGQuality: DefaultQuality,
	}
}

// Result is one prepared image.
type Result struct {
	Data     []byte
	MimeType string
	// Hints are the text notes that accompany the image in the user message:
	// a format conversion note and a dimension note when the image was scaled.
	Hints []string
	// Resized reports whether the dimensions or payload were reduced.
	Resized bool
	// ConvertedFrom is the original MIME type when the format was converted
	// (for example image/bmp -> image/png); empty otherwise.
	ConvertedFrom string
	Width         int
	Height        int
	// OriginalWidth and OriginalHeight are the dimensions of the input image.
	OriginalWidth  int
	OriginalHeight int
}

// passthroughMimes are the formats providers accept inline without conversion.
var passthroughMimes = map[string]bool{
	MimePNG:  true,
	MimeJPEG: true,
	MimeGIF:  true,
	MimeWebP: true,
}

// jpegLadder is the quality ladder tried after Options.JPEGQuality: lower
// qualities trade detail for payload size when an image is still too large.
var jpegLadder = []int{85, 70, 55, 40}

// Process prepares data for inline use. mimeType is the caller's guess (from a
// file extension, an MCP content block or the clipboard); the bytes win, so a
// mislabeled image is still detected by Sniff.
func Process(data []byte, mimeType string, opts Options) (Result, error) {
	if len(data) == 0 {
		return Result{}, ErrConvert
	}
	if opts.MaxWidth <= 0 {
		opts.MaxWidth = DefaultMaxWidth
	}
	if opts.MaxHeight <= 0 {
		opts.MaxHeight = DefaultMaxHeight
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = DefaultMaxBytes
	}
	if opts.JPEGQuality <= 0 || opts.JPEGQuality > 100 {
		opts.JPEGQuality = DefaultQuality
	}

	detected := Sniff(data)
	if detected == "" {
		detected = mimeType
	}
	originalMime := detected
	if originalMime == "" {
		originalMime = "unknown"
	}

	width, height, err := decodeSize(data)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrConvert, err)
	}

	if passthroughMimes[detected] {
		if !opts.AutoResize || (width <= opts.MaxWidth && height <= opts.MaxHeight &&
			base64Len(len(data)) < opts.MaxBytes) {
			// GIF animations and JPEG EXIF orientations pass through as they
			// are: resizing would keep only the first frame and parsing EXIF
			// is out of scope (README known limitations).
			return Result{
				Data:           data,
				MimeType:       detected,
				Width:          width,
				Height:         height,
				OriginalWidth:  width,
				OriginalHeight: height,
			}, nil
		}
	}

	// The image must be decoded: either the format is not inline-safe, or it
	// is too large and has to be re-encoded or scaled.
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrConvert, err)
	}

	result := Result{
		OriginalWidth:  width,
		OriginalHeight: height,
	}
	if !passthroughMimes[detected] {
		result.ConvertedFrom = originalMime
	}

	if !opts.AutoResize {
		encoded, err := encodePNG(decoded)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %v", ErrConvert, err)
		}
		result.Data = encoded
		result.MimeType = MimePNG
		result.Width, result.Height = width, height
		result.Hints = append(result.Hints, fmt.Sprintf("[Image converted from %s to %s.]", originalMime, MimePNG))
		return result, nil
	}

	// Format conversion first: an unsupported format becomes PNG, then the
	// dimension and payload checks run on the converted image (it may still
	// be too large).
	if result.ConvertedFrom != "" {
		encoded, err := encodePNG(decoded)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %v", ErrConvert, err)
		}
		if width <= opts.MaxWidth && height <= opts.MaxHeight && base64Len(len(encoded)) < opts.MaxBytes {
			result.Data = encoded
			result.MimeType = MimePNG
			result.Width, result.Height = width, height
			result.Hints = append(result.Hints, fmt.Sprintf("[Image converted from %s to %s.]", originalMime, MimePNG))
			return result, nil
		}
		// Fall through to the resize loop with the decoded image.
	}

	scaled, scaledMime, scaledW, scaledH, err := resizeToFit(decoded, width, height, opts)
	if err != nil {
		return Result{}, err
	}
	result.Data = scaled
	result.MimeType = scaledMime
	result.Width, result.Height = scaledW, scaledH
	result.Resized = true
	if result.ConvertedFrom != "" {
		result.Hints = append(result.Hints, fmt.Sprintf("[Image converted from %s to %s.]", originalMime, scaledMime))
	}
	result.Hints = append(result.Hints, dimensionNote(width, height, scaledW, scaledH))
	return result, nil
}

// OmittedText maps a Process error to the placeholder text that replaces the
// image, matching pi's omission messages.
func OmittedText(err error) string {
	if errors.Is(err, ErrResize) {
		return OmittedResizeText
	}
	return OmittedConvertText
}

// decodeSize returns the pixel dimensions of an image without decoding its
// pixels.
func decodeSize(data []byte) (int, int, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, errors.New("image has no dimensions")
	}
	return cfg.Width, cfg.Height, nil
}

// base64Len is the length of the standard base64 encoding of n bytes, the
// quantity MaxBytes bounds.
func base64Len(n int) int { return base64.StdEncoding.EncodedLen(n) }

// resizeToFit scales img down until an encoding fits opts.MaxBytes, starting at
// the scale that fits the dimension limits and shrinking by 0.75 each round.
// Every round tries PNG and, for an opaque image, JPEG at the quality ladder;
// the smallest candidate below the limit wins. It returns ErrResize when even
// a 1x1 image does not fit.
func resizeToFit(img image.Image, width, height int, opts Options) ([]byte, string, int, int, error) {
	scale := math.Min(1, math.Min(float64(opts.MaxWidth)/float64(width), float64(opts.MaxHeight)/float64(height)))
	if scale <= 0 {
		scale = 1
	}
	opaque := isOpaque(img)
	for {
		dw := max(1, int(math.Round(float64(width)*scale)))
		dh := max(1, int(math.Round(float64(height)*scale)))
		scaled := scaleImage(img, dw, dh)

		var best []byte
		var bestMime string
		consider := func(data []byte, mimeType string) {
			if data == nil || base64Len(len(data)) >= opts.MaxBytes {
				return
			}
			if best == nil || len(data) < len(best) {
				best, bestMime = data, mimeType
			}
		}
		if encoded, err := encodePNG(scaled); err == nil {
			consider(encoded, MimePNG)
		}
		if opaque {
			for _, quality := range jpegQualities(opts.JPEGQuality) {
				if encoded, err := encodeJPEG(scaled, quality); err == nil {
					consider(encoded, MimeJPEG)
				}
			}
		}
		if best != nil {
			return best, bestMime, dw, dh, nil
		}
		if dw <= 1 && dh <= 1 {
			return nil, "", 0, 0, ErrResize
		}
		scale *= 0.75
	}
}

// jpegQualities returns the quality ladder starting at the configured quality,
// without duplicates.
func jpegQualities(first int) []int {
	out := []int{first}
	seen := map[int]bool{first: true}
	for _, quality := range jpegLadder {
		if !seen[quality] {
			seen[quality] = true
			out = append(out, quality)
		}
	}
	return out
}

// scaleImage resizes img to dw x dh with Catmull-Rom interpolation (the same
// filter pi's image-resize-core uses through sharp).
func scaleImage(img image.Image, dw, dh int) image.Image {
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), xdraw.Src, nil)
	return dst
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// isOpaque reports whether img has no transparent pixels. A transparent image
// must stay PNG: JPEG has no alpha channel and would show the transparent
// areas as a solid color.
func isOpaque(img image.Image) bool {
	if opaque, ok := img.(interface{ Opaque() bool }); ok {
		return opaque.Opaque()
	}
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

// dimensionNote is pi's formatDimensionNote: it tells the model how to map the
// coordinates it sees back to the original image.
func dimensionNote(originalW, originalH, displayedW, displayedH int) string {
	scale := float64(originalW) / float64(displayedW)
	return fmt.Sprintf("[Image: original %dx%d, displayed at %dx%d. Multiply coordinates by %.2f to map to original image.]",
		originalW, originalH, displayedW, displayedH, scale)
}
