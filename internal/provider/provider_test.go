package provider

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/pi"
)

type stubProvider struct{ options Options }

func (s *stubProvider) ID() string  { return s.options.ID }
func (s *stubProvider) API() string { return s.options.API }
func (s *stubProvider) Stream(context.Context, Request) (Stream, error) {
	return nil, errors.New("not implemented")
}

func TestRegistryBuild(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register("test-api", func(options Options) (Provider, error) {
		return &stubProvider{options: options}, nil
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := registry.Register("test-api", func(Options) (Provider, error) { return nil, nil }); err == nil {
		t.Error("duplicate registration should fail")
	}
	if !registry.Has("test-api") {
		t.Error("Has should be true")
	}
	built, err := registry.Build(Options{ID: "p1", API: "test-api"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.ID() != "p1" || built.API() != "test-api" {
		t.Errorf("built = %+v", built)
	}

	_, err = registry.Build(Options{ID: "p2", API: "unknown-api"})
	if !errors.Is(err, pi.ErrUnsupportedAPI) {
		t.Fatalf("err = %v", err)
	}
	if got := err.Error(); !strings.Contains(got, "p2") || !strings.Contains(got, "test-api") {
		t.Errorf("error should name the provider and supported apis: %v", err)
	}
}

func TestRegistryAPIs(t *testing.T) {
	registry := NewRegistry()
	_ = registry.Register("b-api", func(Options) (Provider, error) { return nil, nil })
	_ = registry.Register("a-api", func(Options) (Provider, error) { return nil, nil })
	apis := registry.APIs()
	if len(apis) != 2 || apis[0] != "a-api" || apis[1] != "b-api" {
		t.Errorf("APIs = %v", apis)
	}
}

func TestToolResultText(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", EmptyToolResultText},
		{"whitespace", " \n\t", EmptyToolResultText},
		{"text", "ok", "ok"},
		{"keeps inner whitespace", " a b ", " a b "},
	}
	for _, test := range cases {
		if got := ToolResultText(test.in); got != test.want {
			t.Errorf("%s: ToolResultText(%q) = %q, want %q", test.name, test.in, got, test.want)
		}
	}
}
