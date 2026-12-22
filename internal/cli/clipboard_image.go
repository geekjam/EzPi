package cli

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
)

// readClipboardImage reads an image from the system clipboard, writes it as a
// temporary PNG file and returns that path (task 041). When the clipboard
// holds no image it returns ("", nil): the caller falls back to the terminal's
// own text paste.
func readClipboardImage() (string, error) {
	data, err := readClipboardImagePNG()
	if err != nil || len(data) == 0 {
		return "", nil
	}
	return writeClipboardImageFile(data)
}

// writeClipboardImageFile writes PNG bytes to a 0600 temporary file named
// ezpi-clipboard-<random>.png and returns its path. The files are not cleaned
// up (they live in the system temp directory, like pi's clipboard paste), so
// the @path token in the editor stays valid for the turn that uses it.
func writeClipboardImageFile(data []byte) (string, error) {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	name := "ezpi-clipboard-" + hex.EncodeToString(random[:]) + ".png"
	path := filepath.Join(os.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}
