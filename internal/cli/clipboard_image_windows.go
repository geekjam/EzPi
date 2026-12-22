//go:build windows

package cli

import (
	"bytes"
	"image/png"
	"runtime"
	"unsafe"
)

// Windows clipboard formats holding a device-independent bitmap.
const (
	cfDIB   = 8
	cfDIBV5 = 17
)

var (
	procGetClipboardData = user32.NewProc("GetClipboardData")
	procGlobalSize       = kernel32.NewProc("GlobalSize")
)

// readClipboardImagePNG reads CF_DIBV5 (preferred, keeps alpha) or CF_DIB from
// the clipboard, decodes the DIB itself (see dibImage) and re-encodes it as
// PNG. Any failure, including "no image on the clipboard", returns ("", nil).
func readClipboardImagePNG() ([]byte, error) {
	dib, ok := readClipboardDIB()
	if !ok {
		return nil, nil
	}
	img, err := dibImage(dib)
	if err != nil {
		return nil, nil
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, nil
	}
	return buf.Bytes(), nil
}

// readClipboardDIB copies the DIB payload of the clipboard. The clipboard is
// opened once and both formats are tried while it is open; GetClipboardData
// may only be called with the clipboard open.
func readClipboardDIB() ([]byte, bool) {
	if err := openClipboard(); err != nil {
		return nil, false
	}
	defer procCloseClipboard.Call()
	for _, format := range []uintptr{cfDIBV5, cfDIB} {
		handle, _, _ := procGetClipboardData.Call(format)
		if handle == 0 {
			continue
		}
		size, _, _ := procGlobalSize.Call(handle)
		if size < 16 {
			continue
		}
		ptr, _, _ := procGlobalLock.Call(handle)
		if ptr == 0 {
			continue
		}
		data := make([]byte, size)
		procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&data[0])), ptr, size)
		procGlobalUnlock.Call(handle)
		runtime.KeepAlive(data)
		return data, true
	}
	return nil, false
}
