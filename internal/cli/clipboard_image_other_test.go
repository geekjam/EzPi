//go:build !windows

package cli

import "testing"

func TestXclipArgs(t *testing.T) {
	targets := xclipTargetsArgs()
	want := []string{"-selection", "clipboard", "-t", "TARGETS", "-o"}
	if len(targets) != len(want) {
		t.Fatalf("targets args = %v", targets)
	}
	for i := range want {
		if targets[i] != want[i] {
			t.Fatalf("targets args = %v; want %v", targets, want)
		}
	}
	image := xclipImageArgs()
	wantImage := []string{"-selection", "clipboard", "-t", "image/png", "-o"}
	for i := range wantImage {
		if i >= len(image) || image[i] != wantImage[i] {
			t.Fatalf("image args = %v; want %v", image, wantImage)
		}
	}
}

func TestRunClipboardToolMissingCommand(t *testing.T) {
	if out := runClipboardTool("ezpi-no-such-clipboard-tool"); out != nil {
		t.Errorf("missing tool returned %q, want nil", out)
	}
}
