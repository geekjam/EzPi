package render

import (
	"image/color"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// listTheme returns distinct colors for the roles the list test checks, so a
// test can tell the marker apart from the item text.
type listTheme struct{}

func (listTheme) Color(role string) color.Color {
	switch role {
	case "mdListBullet":
		return lipgloss.Color("9")
	case "text":
		return lipgloss.Color("7")
	}
	return nil
}

func (listTheme) Spec(role string) string {
	switch role {
	case "mdListBullet":
		return "9"
	case "text":
		return "7"
	}
	return ""
}

// Markdown must keep the list markers: glamour takes them from the style's
// BlockPrefix, so a color-only Item/Enumeration override drops "• " and ". "
// and ordered items render as "1UFW" instead of "1. UFW".
func TestMarkdownListMarkers(t *testing.T) {
	out := Markdown(listTheme{}, "1. one\n2. two\n\n- bullet a\n- bullet b\n", 60)
	lines := strings.Split(ansi.Strip(out), "\n")
	var got []string
	for _, line := range lines {
		if s := strings.TrimRight(line, " "); s != "" {
			got = append(got, s)
		}
	}
	want := []string{"1. one", "2. two", "• bullet a", "• bullet b"}
	if len(got) != len(want) {
		t.Fatalf("lines = %q; want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q; want %q", i, got[i], want[i])
		}
	}
	if !strings.Contains(out, "\x1b[") {
		t.Errorf("markers must stay styled, got %q", out)
	}
}
