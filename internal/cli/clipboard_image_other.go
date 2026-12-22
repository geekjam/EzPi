//go:build !windows

package cli

import (
	"bytes"
	"os/exec"
	"runtime"
)

// readClipboardImagePNG reads a PNG image from the platform clipboard: macOS
// uses pngpaste, Linux tries wl-paste and then xclip. A missing tool or an
// empty clipboard returns ("", nil) so the caller falls back to text paste.
func readClipboardImagePNG() ([]byte, error) {
	if runtime.GOOS == "darwin" {
		return runClipboardTool("pngpaste", "-"), nil
	}
	if _, err := exec.LookPath("wl-paste"); err == nil {
		if out := runClipboardTool("wl-paste", "--type", "image/png"); len(out) > 0 {
			return out, nil
		}
	}
	if _, err := exec.LookPath("xclip"); err == nil {
		if targets := runClipboardTool("xclip", xclipTargetsArgs()...); bytes.Contains(targets, []byte("image/png")) {
			if out := runClipboardTool("xclip", xclipImageArgs()...); len(out) > 0 {
				return out, nil
			}
		}
	}
	return nil, nil
}

// runClipboardTool runs name with args and returns its stdout, or nil when the
// command fails or prints nothing.
func runClipboardTool(name string, args ...string) []byte {
	out, err := exec.Command(name, args...).Output()
	if err != nil || len(out) == 0 {
		return nil
	}
	return out
}

// xclipTargetsArgs and xclipImageArgs build the xclip argument lists: ask for
// the offered targets, then for the PNG payload itself.
func xclipTargetsArgs() []string {
	return []string{"-selection", "clipboard", "-t", "TARGETS", "-o"}
}

func xclipImageArgs() []string {
	return []string{"-selection", "clipboard", "-t", "image/png", "-o"}
}
