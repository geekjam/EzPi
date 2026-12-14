// Package text holds the display-safety primitives every renderer shares:
// sanitizing untrusted bytes before they enter a block, and measuring, cutting,
// folding and padding text in terminal cells.
//
// Width deliberately uses [ansi.WcWidth] (one cell count per codepoint) rather
// than grapheme clustering, because that is what the terminal renderer
// (bubbletea/ultraviolet) uses to place cells by default: a ZWJ emoji family is
// eight cells, not two. Aligning the two directions means a line measured with
// Width is never wider than the renderer expects, so the rail and the frame
// stay intact. The cost is overestimating some emoji clusters; a line that is
// too short is safe, a line that is too wide is not.
//
// Sanitize strips every escape sequence, including color, because it guards
// untrusted bytes (tool output, extension display blocks). SanitizeStyled is the
// exit-side variant that keeps SGR color and drops everything else; the TUI
// draws with it so the frame cannot be disturbed while themes keep working.
//
// Two worked examples of why the two directions exist: an unterminated OSC in a
// line makes the renderer decide the line is not independent and repaint the
// whole frame, and a `\r` in tool output is taken as "column 0", overwriting the
// row (rail included). Both are stopped at the entry; the exit pass only has to
// guarantee the row width, the reset, and no leftover control bytes.
package text
