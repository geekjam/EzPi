package picker

import (
	"strings"
	"testing"
)

func TestSettingsIncludesExtensionsToggle(t *testing.T) {
	settings := NewSettings([]string{"system", "dark"}, []string{"off", "high"},
		"system", "high", true, true, true, true)
	if got := settings.Value("extensions"); got != "on" {
		t.Fatalf("extensions = %q", got)
	}
	if !strings.Contains(settings.Summary(), "extensions=on") {
		t.Fatalf("summary = %q", settings.Summary())
	}

	// Cycle to the bottom row and flip it off.
	for i := 0; i < 5; i++ {
		settings.Move(1)
	}
	key, value := settings.Cycle(1)
	if key != "extensions" || value != "off" {
		t.Fatalf("cycle = %q %q", key, value)
	}
	if !strings.Contains(settings.Summary(), "extensions=off") {
		t.Fatalf("summary = %q", settings.Summary())
	}
}

func TestSettingsDefaultsExtensionsOff(t *testing.T) {
	settings := NewSettings([]string{"system"}, nil, "system", "off", false, false, false, false)
	if got := settings.Value("extensions"); got != "off" {
		t.Fatalf("extensions = %q", got)
	}
}
