package tui

import (
	"regexp"

	"charm.land/lipgloss/v2"
)

var ansiPattern = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

func stripANSI(s string) string { return ansiPattern.ReplaceAllString(s, "") }

func visibleWidth(s string) int { return lipgloss.Width(s) }
