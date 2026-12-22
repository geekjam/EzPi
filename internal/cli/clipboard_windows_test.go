//go:build windows

package cli

import (
	"bytes"
	"image/png"
	"os"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

// readClipboardText reads CF_UNICODETEXT back through the Win32 API. It is a
// test helper so the round trip does not depend on another process.
func readClipboardText(t *testing.T) (string, bool) {
	t.Helper()
	if ret, _, _ := procOpenClipboard.Call(0); ret == 0 {
		return "", false
	}
	defer procCloseClipboard.Call()
	handle, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if handle == 0 {
		return "", false
	}
	size, _, _ := procGlobalSize.Call(handle)
	if size < 2 {
		return "", false
	}
	ptr, _, _ := procGlobalLock.Call(handle)
	if ptr == 0 {
		return "", false
	}
	defer procGlobalUnlock.Call(handle)
	units := make([]uint16, size/2)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&units[0])), ptr, size)
	runtime.KeepAlive(units)
	return syscall.UTF16ToString(units), true
}

func TestWriteClipboardRoundTrip(t *testing.T) {
	if os.Getenv("CI") != "" {
		t.Skip("the clipboard is not reliable in headless CI sessions")
	}
	previous, hadPrevious := readClipboardText(t)
	text := "中文🙂 mixed 123"
	if err := writeClipboard(text); err != nil {
		t.Fatalf("writeClipboard: %v", err)
	}
	got, ok := readClipboardText(t)
	if !ok {
		t.Fatal("cannot read the clipboard back")
	}
	if got != text {
		t.Errorf("clipboard = %q; want %q", got, text)
	}
	if hadPrevious {
		if err := writeClipboard(previous); err != nil {
			t.Errorf("restore clipboard: %v", err)
		}
	}
}

func TestReadClipboardImageRoundTrip(t *testing.T) {
	if os.Getenv("CI") != "" {
		t.Skip("the clipboard is not reliable in headless CI sessions")
	}
	previous, hadPrevious := readClipboardText(t)
	text := "clipboard text"
	if err := writeClipboard(text); err != nil {
		t.Fatalf("writeClipboard: %v", err)
	}
	// With text (and no image) on the clipboard the image reader reports none.
	if data, err := readClipboardImagePNG(); err != nil || len(data) != 0 {
		t.Errorf("readClipboardImagePNG on text clipboard = %d bytes, %v", len(data), err)
	}
	if hadPrevious {
		_ = writeClipboard(previous)
	}
}

// writeClipboardDIB puts a packed DIB on the clipboard as CF_DIBV5, the format
// the image reader prefers. It mirrors what an application does when it copies
// a bitmap.
func writeClipboardDIB(t *testing.T, dib []byte) {
	t.Helper()
	handle, _, callErr := procGlobalAlloc.Call(gmemMoveable, uintptr(len(dib)))
	if handle == 0 {
		t.Fatalf("GlobalAlloc: %v", callErr)
	}
	ptr, _, callErr := procGlobalLock.Call(handle)
	if ptr == 0 {
		procGlobalFree.Call(handle)
		t.Fatalf("GlobalLock: %v", callErr)
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&dib[0])), uintptr(len(dib)))
	runtime.KeepAlive(dib)
	procGlobalUnlock.Call(handle)

	if err := openClipboard(); err != nil {
		procGlobalFree.Call(handle)
		t.Fatal(err)
	}
	defer procCloseClipboard.Call()
	if ret, _, callErr := procEmptyClipboard.Call(); ret == 0 {
		procGlobalFree.Call(handle)
		t.Fatalf("EmptyClipboard: %v", callErr)
	}
	if ret, _, callErr := procSetClipboardData.Call(cfDIBV5, handle); ret == 0 {
		procGlobalFree.Call(handle)
		t.Fatalf("SetClipboardData: %v", callErr)
	}
}

// TestReadClipboardImageDIBV5RoundTrip copies a bitmap onto the real clipboard
// and reads it back through readClipboardImagePNG. It covers the exact layout
// Windows produces for a copied bitmap (BI_BITFIELDS, alpha mask 0, masks
// repeated after the V5 header), which once made the reader silently return
// nothing.
func TestReadClipboardImageDIBV5RoundTrip(t *testing.T) {
	if os.Getenv("CI") != "" {
		t.Skip("the clipboard is not reliable in headless CI sessions")
	}
	previous, hadPrevious := readClipboardText(t)
	defer func() {
		if hadPrevious {
			_ = writeClipboard(previous)
		}
	}()

	const w, h = 4, 4
	dib := dibBuilder{
		headerSize:  124,
		width:       w,
		height:      h,
		bpp:         32,
		compression: biBitFields,
		maskTable:   12,
		r:           0x00ff0000,
		g:           0x0000ff00,
		b:           0x000000ff,
		pixels: packRows(w, h, 4, false, func(x, y int) []byte {
			return []byte{0x00, 0x00, 0xff, 0x00} // pure red (BGRA)
		}),
	}.build()
	writeClipboardDIB(t, dib)

	data, err := readClipboardImagePNG()
	if err != nil {
		t.Fatalf("readClipboardImagePNG: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("readClipboardImagePNG returned no image for a DIBV5 clipboard")
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	if img.Bounds().Dx() != w || img.Bounds().Dy() != h {
		t.Fatalf("bounds = %v; want %dx%d", img.Bounds(), w, h)
	}
	r, g, b, a := img.At(1, 1).RGBA()
	if uint8(r>>8) != 0xff || uint8(g>>8) != 0 || uint8(b>>8) != 0 || uint8(a>>8) != 0xff {
		t.Errorf("pixel = %d,%d,%d,%d; want 255,0,0,255", r>>8, g>>8, b>>8, a>>8)
	}
}
