package config

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files")

// jsoncTestdata is the repository level fixture directory.
var jsoncTestdata = filepath.Join("..", "..", "testdata", "jsonc")

func TestStripJSONC(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "double slash inside string",
			in:   `{"url": "https://x//y"}`,
			want: `{"url": "https://x//y"}`,
		},
		{
			name: "comma brace inside string",
			in:   `{"s": "a,}"}`,
			want: `{"s": "a,}"}`,
		},
		{
			name: "trailing comma object",
			in:   `{"a": 1,}`,
			want: `{"a": 1}`,
		},
		{
			name: "trailing comma array",
			in:   `[1,2,]`,
			want: `[1,2]`,
		},
		{
			name: "line comment keeps newline",
			in:   "{\"a\": 1, // c\n}",
			want: "{\"a\": 1 \n}",
		},
		{
			name: "trailing comma across newlines",
			in:   "{\"a\": 1,\n\t\n}",
			want: "{\"a\": 1\n\t\n}",
		},
		{
			name: "block comment untouched",
			in:   `/* c */`,
			want: `/* c */`,
		},
		{
			name: "escaped quote keeps comment text",
			in:   `{"s": "a\"//b"}`,
			want: `{"s": "a\"//b"}`,
		},
		{
			name: "escaped backslash before quote",
			in:   `{"s": "a\\", "t": "//x"}`,
			want: `{"s": "a\\", "t": "//x"}`,
		},
		{
			name: "unterminated string falls back to scanning",
			in:   `{"a": "x // y`,
			want: `{"a": "x `,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(StripJSONC([]byte(tt.in))); got != tt.want {
				t.Fatalf("StripJSONC(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestStripJSONCGolden(t *testing.T) {
	const name = "valid.comments"
	in, err := os.ReadFile(filepath.Join(jsoncTestdata, name+".jsonc"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(StripJSONC(in))
	goldenPath := filepath.Join(jsoncTestdata, name+".golden")
	if *updateGolden {
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("strip output differs from %s:\n--- got ---\n%s\n--- want ---\n%s", goldenPath, got, want)
	}
}

func TestUnmarshalJSONC(t *testing.T) {
	t.Run("comments and trailing commas", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join(jsoncTestdata, "valid.comments.jsonc"))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := UnmarshalJSONC(data, &v); err != nil {
			t.Fatal(err)
		}
		if got := v["url"]; got != "https://example.invalid/x//y" {
			t.Fatalf("url = %v", got)
		}
		values, ok := v["values"].([]any)
		if !ok || len(values) != 2 {
			t.Fatalf("values = %#v", v["values"])
		}
	})

	t.Run("bom", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join(jsoncTestdata, "bom.jsonc"))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := UnmarshalJSONC(data, &v); err != nil {
			t.Fatal(err)
		}
		if v["bom"] != true {
			t.Fatalf("bom = %#v", v["bom"])
		}
	})

	t.Run("block comment is invalid", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join(jsoncTestdata, "block-comment.jsonc"))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		err = UnmarshalJSONC(data, &v)
		if err == nil {
			t.Fatal("expected a syntax error")
		}
		if !strings.Contains(err.Error(), "line 2") {
			t.Fatalf("error should point at line 2: %v", err)
		}
	})

	t.Run("error position", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join(jsoncTestdata, "error-position.jsonc"))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		err = UnmarshalJSONC(data, &v)
		if err == nil {
			t.Fatal("expected a syntax error")
		}
		if !strings.Contains(err.Error(), "line 3") {
			t.Fatalf("error should report line 3: %v", err)
		}
	})

	t.Run("integers keep json.Number", func(t *testing.T) {
		var v map[string]any
		if err := UnmarshalJSONC([]byte(`{"n": 380000}`), &v); err != nil {
			t.Fatal(err)
		}
		num, ok := v["n"].(json.Number)
		if !ok || num.String() != "380000" {
			t.Fatalf("n = %#v", v["n"])
		}
	})

	t.Run("trailing data", func(t *testing.T) {
		var v map[string]any
		if err := UnmarshalJSONC([]byte(`{"a":1} {"b":2}`), &v); err == nil {
			t.Fatal("expected an error for trailing data")
		}
	})
}
