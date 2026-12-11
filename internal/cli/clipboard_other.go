//go:build !windows

package cli

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// writeClipboard copies text with the platform clipboard tool (pbcopy on
// macOS, wl-copy/xclip elsewhere).
func writeClipboard(text string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("pbcopy")
	} else if _, err := exec.LookPath("wl-copy"); err == nil {
		cmd = exec.Command("wl-copy")
	} else {
		cmd = exec.Command("xclip", "-selection", "clipboard")
	}
	cmd.Stdin = strings.NewReader(text)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("clipboard: %w", err)
	}
	return nil
}
