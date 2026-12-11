package tui

import (
	"strings"
	"testing"
)

func TestStartupHeaderListsResourcesHorizontally(t *testing.T) {
	opts := StartupOptions{
		Version:      "1.2.3",
		ContextFiles: []string{"~/.pi/agent/AGENTS.md", "AGENTS.md"},
		Skills:       []string{"vision-tools", "ezdoc", "ezplan"},
		Prompts:      []string{"review", "ezask"},
		Themes:       []string{"dark"},
		Compat:       []string{"packages: 1 个（npm:demo）未加载 —— ezpi 不执行 TypeScript 扩展"},
	}
	want := []string{
		"ezpi v1.2.3",
		"escape interrupt · ctrl+c/ctrl+d clear/exit · / commands · ! bash · ctrl+o more",
		"Press ctrl+o to show full startup help and loaded resources.",
		"",
		"[Context]",
		"  AGENTS.md, ~/.pi/agent/AGENTS.md",
		"[Skills]",
		"  ezdoc, ezplan, vision-tools",
		"[Prompts]",
		"  /ezask, /review",
		"[Themes]",
		"  dark",
		"[Compat]",
		"  packages: 1 个（npm:demo）未加载 —— ezpi 不执行 TypeScript 扩展",
	}
	got := opts.Header()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("header =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestStartupHeaderOmitsEmptySectionsAndCleansValues(t *testing.T) {
	opts := StartupOptions{
		Skills: []string{" b ", "", "a", "b", "   "},
	}
	got := opts.Header()
	want := []string{
		"ezpi vdev",
		"escape interrupt · ctrl+c/ctrl+d clear/exit · / commands · ! bash · ctrl+o more",
		"Press ctrl+o to show full startup help and loaded resources.",
		"",
		"[Skills]",
		"  a, b",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("header =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestHeaderWrapsWithHangingIndent(t *testing.T) {
	line := "  ezdoc, ezplan, vision-tools, skills-with-a-very-long-name"
	for _, width := range []int{12, 24, 40} {
		lines := wrapHeader(line, width)
		if len(lines) < 2 {
			t.Fatalf("width %d: expected a wrap, got %q", width, lines)
		}
		for _, wrapped := range lines {
			if !strings.HasPrefix(wrapped, "  ") {
				t.Errorf("width %d: %q lost its hanging indent", width, wrapped)
			}
			if got := visibleWidth(wrapped); got > width {
				t.Errorf("width %d: %q is %d cells", width, wrapped, got)
			}
		}
		if got, want := strings.Join(lines, ""), strings.ReplaceAll(line, " ", ""); strings.ReplaceAll(got, " ", "") != want {
			t.Errorf("width %d: content = %q, want %q", width, got, want)
		}
	}
}

func TestTranscriptRendersHeaderListOnWrappedIndentedLines(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(24, 10)
	tr.Add(&Entry{Kind: EntryHeader, Text: "[Skills]"})
	tr.Add(&Entry{Kind: EntryHeader, Text: "  ezdoc, ezplan, vision-tools, extra-skill"})

	lines := tr.Lines()
	if len(lines) < 3 {
		t.Fatalf("lines = %q, want a wrapped skill list", lines)
	}
	if lines[0] != "[Skills]" {
		t.Fatalf("first line = %q", lines[0])
	}
	for _, line := range lines[1:] {
		if !strings.HasPrefix(line, "  ") {
			t.Errorf("%q lost its hanging indent", line)
		}
		if got := visibleWidth(line); got > 24 {
			t.Errorf("%q is %d cells, want <= 24", line, got)
		}
	}
}
