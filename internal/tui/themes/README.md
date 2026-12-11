# Built-in themes

`dark.json` and `light.json` are copied verbatim from pi 1.5.2
(`dist/modes/interactive/theme/`), the reference ezpi aligns its colors with.
pi is MIT licensed; the original copyright belongs to its authors.

They are embedded into the binary and parsed through `internal/tui/theme.go`,
including pi's OKHSL color form, so a theme written for pi renders the same
colors in ezpi.
