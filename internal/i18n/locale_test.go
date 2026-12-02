package i18n

import "testing"

func TestResolveLanguage(t *testing.T) {
	for _, tc := range []struct {
		setting   Language
		preferred []string
		want      Language
	}{
		{System, []string{"zh-Hant-TW", "en-US"}, Chinese},
		{System, []string{"fr-FR", "zh-CN"}, English},
		{System, nil, English},
		{"unknown", []string{"zh_Hans"}, Chinese},
		{English, []string{"zh-CN"}, English},
		{Chinese, []string{"en-US"}, Chinese},
	} {
		if got := resolve(tc.setting, tc.preferred); got != tc.want {
			t.Errorf("resolve(%q, %v) = %q, want %q", tc.setting, tc.preferred, got, tc.want)
		}
	}
}

func TestNamedArgumentsPreserveUserText(t *testing.T) {
	text := "{name}: {count} ({name})"
	if got := format(text, []any{"name", "测试 {count}", "count", 3}); got != "测试 {count}: 3 (测试 {count})" {
		t.Fatalf("formatted text = %q", got)
	}
}

func TestPluralForm(t *testing.T) {
	m := message{forms: map[string]string{"one": "{count} session", "other": "{count} sessions"}}
	if got := format(m.plural(English, 1), []any{"count", 1}); got != "1 session" {
		t.Fatalf("singular = %q", got)
	}
	if got := format(m.plural(English, 2), []any{"count", 2}); got != "2 sessions" {
		t.Fatalf("plural = %q", got)
	}
}
