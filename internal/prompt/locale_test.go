package prompt

import "testing"

func TestNormalizeLocale(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"zh_CN.UTF-8", "zh-CN"},
		{"en_US.UTF-8", "en-US"},
		{"en_US.UTF-8@euro", "en-US"},
		{"zh-CN", "zh-CN"},
		{"zh_cn", "zh-CN"},
		{"de_DE", "de-DE"},
		{"ja_JP", "ja-JP"},
		{"sr_RS.UTF-8@latin", "sr-RS"},
		{"zh_Hans_CN", "zh-Hans-CN"},
		{"C", ""},
		{"POSIX", ""},
		{"", ""},
		{"  ", ""},
		{"C.UTF-8", ""},
	}
	for _, tc := range cases {
		if got := normalizeLocale(tc.raw); got != tc.want {
			t.Errorf("normalizeLocale(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestDetectLanguage(t *testing.T) {
	envFrom := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}

	t.Run("windows uses the platform locale", func(t *testing.T) {
		got := detectLanguage("windows", envFrom(map[string]string{"LANG": "en_US.UTF-8"}),
			func() string { return "zh-CN" })
		if got != "zh-CN" {
			t.Errorf("detectLanguage = %q, want zh-CN", got)
		}
	})

	t.Run("windows falls back to the environment", func(t *testing.T) {
		got := detectLanguage("windows", envFrom(map[string]string{"LANG": "de_DE.UTF-8"}),
			func() string { return "" })
		if got != "de-DE" {
			t.Errorf("detectLanguage = %q, want de-DE", got)
		}
	})

	t.Run("windows without a platform hook", func(t *testing.T) {
		got := detectLanguage("windows", envFrom(map[string]string{"LC_ALL": "ja_JP.UTF-8"}), nil)
		if got != "ja-JP" {
			t.Errorf("detectLanguage = %q, want ja-JP", got)
		}
	})

	t.Run("unix precedence", func(t *testing.T) {
		values := map[string]string{"LC_ALL": "zh_CN.UTF-8", "LC_MESSAGES": "fr_FR.UTF-8", "LANG": "en_US.UTF-8"}
		if got := detectLanguage("linux", envFrom(values), func() string { return "ignored" }); got != "zh-CN" {
			t.Errorf("LC_ALL should win: %q", got)
		}
		delete(values, "LC_ALL")
		if got := detectLanguage("linux", envFrom(values), nil); got != "fr-FR" {
			t.Errorf("LC_MESSAGES should win: %q", got)
		}
		delete(values, "LC_MESSAGES")
		if got := detectLanguage("linux", envFrom(values), nil); got != "en-US" {
			t.Errorf("LANG should be the fallback: %q", got)
		}
	})

	t.Run("nothing set", func(t *testing.T) {
		if got := detectLanguage("linux", envFrom(nil), nil); got != "" {
			t.Errorf("detectLanguage = %q, want empty", got)
		}
		if got := detectLanguage("linux", envFrom(map[string]string{"LANG": "C"}), nil); got != "" {
			t.Errorf("C locale should be unknown: %q", got)
		}
	})
}
