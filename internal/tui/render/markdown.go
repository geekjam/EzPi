package render

import (
	"strings"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"

	"github.com/geekjam/ezpi/internal/text"
)

// Markdown renders assistant text with glamour, mapping pi's markdown theme
// roles onto glamour's style config so code blocks, headings, and links match
// the terminal theme (Standards.md §9.1).
func Markdown(theme Colors, markdown string, width int) string {
	markdown = strings.TrimRight(text.Sanitize(markdown), "\n")
	if markdown == "" {
		return ""
	}
	if width < 20 {
		width = 20
	}
	renderer, err := glamour.NewTermRenderer(
		glamour.WithStyles(markdownStyles(theme)),
		glamour.WithWordWrap(width),
		glamour.WithPreservedNewLines(),
	)
	if err != nil {
		return markdown
	}
	out, err := renderer.Render(markdown)
	if err != nil {
		return markdown
	}
	// glamour lays out with its own width table and pads short lines. Where it
	// measures a cluster narrower than ansi.WcWidth (Devanagari conjuncts, ZWJ
	// emoji), the padding alone pushes a line past the budget; clamping it here
	// keeps the render contract rather than waiting for the view pass.
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	for i, line := range lines {
		lines[i] = text.Truncate(line, width, "")
	}
	return strings.Join(lines, "\n")
}

func markdownStyles(theme Colors) ansi.StyleConfig {
	zero := uint(0)
	two := uint(2)
	one := uint(1)
	yes := true

	styles := ansi.StyleConfig{
		Document: ansi.StyleBlock{
			StylePrimitive: ansi.StylePrimitive{Color: spec(theme, "text")},
			Margin:         &zero,
		},
		Paragraph: ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{}},
		Heading:   ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Bold: &yes, Color: spec(theme, "mdHeading")}},
		H1:        ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Bold: &yes, Color: spec(theme, "mdHeading")}},
		H2:        ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Bold: &yes, Color: spec(theme, "mdHeading")}},
		H3:        ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Bold: &yes, Color: spec(theme, "mdHeading")}},
		H4:        ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Bold: &yes, Color: spec(theme, "mdHeading")}},
		H5:        ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Bold: &yes, Color: spec(theme, "mdHeading")}},
		H6:        ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Bold: &yes, Color: spec(theme, "mdHeading")}},
		Text:      ansi.StylePrimitive{Color: spec(theme, "text")},
		Emph:      ansi.StylePrimitive{Italic: &yes},
		Strong:    ansi.StylePrimitive{Bold: &yes},
		HorizontalRule: ansi.StylePrimitive{
			Color:  spec(theme, "mdHr"),
			Format: "\n────────\n",
		},
		Link:     ansi.StylePrimitive{Color: spec(theme, "mdLink"), Underline: &yes},
		LinkText: ansi.StylePrimitive{Color: spec(theme, "mdLink")},
		Image:    ansi.StylePrimitive{Color: spec(theme, "mdLink"), Underline: &yes},
		ImageText: ansi.StylePrimitive{
			Color:  spec(theme, "mdLinkUrl"),
			Format: "Image: {{.text}} →",
		},
		// glamour draws the marker from BlockPrefix and replaces its default
		// "• " / ". " whenever a style is supplied, so a color-only
		// override silently drops bullets and ordered numbers. Keep the glyphs.
		Item:        ansi.StylePrimitive{Color: spec(theme, "mdListBullet"), BlockPrefix: "• "},
		Enumeration: ansi.StylePrimitive{Color: spec(theme, "mdListBullet"), BlockPrefix: ". "},
		Task: ansi.StyleTask{
			Ticked:   "[✓] ",
			Unticked: "[ ] ",
		},
		Code: ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: spec(theme, "mdCode")}},
		CodeBlock: ansi.StyleCodeBlock{
			StyleBlock: ansi.StyleBlock{
				StylePrimitive: ansi.StylePrimitive{Color: spec(theme, "mdCodeBlock")},
				Indent:         &two,
			},
			Chroma: chromaStyles(theme),
		},
		BlockQuote: ansi.StyleBlock{
			StylePrimitive: ansi.StylePrimitive{Color: spec(theme, "mdQuote")},
			Indent:         &one,
			IndentToken:    stringPtr("│ "),
		},
		List: ansi.StyleList{
			StyleBlock: ansi.StyleBlock{
				StylePrimitive: ansi.StylePrimitive{Color: spec(theme, "text")},
			},
			LevelIndent: 2,
		},
	}
	return styles
}

func chromaStyles(theme Colors) *ansi.Chroma {
	return &ansi.Chroma{
		Text:              ansi.StylePrimitive{Color: spec(theme, "mdCodeBlock")},
		Error:             ansi.StylePrimitive{Color: spec(theme, "error")},
		Comment:           ansi.StylePrimitive{Color: spec(theme, "syntaxComment")},
		CommentPreproc:    ansi.StylePrimitive{Color: spec(theme, "syntaxComment")},
		Keyword:           ansi.StylePrimitive{Color: spec(theme, "syntaxKeyword")},
		KeywordReserved:   ansi.StylePrimitive{Color: spec(theme, "syntaxKeyword")},
		KeywordNamespace:  ansi.StylePrimitive{Color: spec(theme, "syntaxKeyword")},
		KeywordType:       ansi.StylePrimitive{Color: spec(theme, "syntaxType")},
		Operator:          ansi.StylePrimitive{Color: spec(theme, "syntaxOperator")},
		Punctuation:       ansi.StylePrimitive{Color: spec(theme, "syntaxPunctuation")},
		Name:              ansi.StylePrimitive{Color: spec(theme, "text")},
		NameBuiltin:       ansi.StylePrimitive{Color: spec(theme, "syntaxType")},
		NameTag:           ansi.StylePrimitive{Color: spec(theme, "syntaxKeyword")},
		NameAttribute:     ansi.StylePrimitive{Color: spec(theme, "syntaxVariable")},
		NameClass:         ansi.StylePrimitive{Color: spec(theme, "syntaxType")},
		NameConstant:      ansi.StylePrimitive{Color: spec(theme, "syntaxNumber")},
		NameDecorator:     ansi.StylePrimitive{Color: spec(theme, "syntaxFunction")},
		NameException:     ansi.StylePrimitive{Color: spec(theme, "syntaxType")},
		NameFunction:      ansi.StylePrimitive{Color: spec(theme, "syntaxFunction")},
		NameOther:         ansi.StylePrimitive{Color: spec(theme, "syntaxVariable")},
		Literal:           ansi.StylePrimitive{Color: spec(theme, "syntaxNumber")},
		LiteralNumber:     ansi.StylePrimitive{Color: spec(theme, "syntaxNumber")},
		LiteralDate:       ansi.StylePrimitive{Color: spec(theme, "syntaxString")},
		LiteralString:     ansi.StylePrimitive{Color: spec(theme, "syntaxString")},
		GenericDeleted:    ansi.StylePrimitive{Color: spec(theme, "toolDiffRemoved")},
		GenericInserted:   ansi.StylePrimitive{Color: spec(theme, "toolDiffAdded")},
		GenericEmph:       ansi.StylePrimitive{Italic: boolPtr(true)},
		GenericStrong:     ansi.StylePrimitive{Bold: boolPtr(true)},
		GenericSubheading: ansi.StylePrimitive{Color: spec(theme, "mdHeading")},
	}
}

func spec(theme Colors, role string) *string {
	specer, ok := theme.(interface{ Spec(string) string })
	if !ok {
		return nil
	}
	value := specer.Spec(role)
	if value == "" {
		return nil
	}
	return &value
}

func stringPtr(value string) *string { return &value }
func boolPtr(value bool) *bool       { return &value }
