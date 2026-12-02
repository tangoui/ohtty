// Package i18n supplies product messages to the window and background service.
package i18n

import (
	"strings"

	tango "github.com/tangoui/tango/i18n"
)

type Language string

const (
	System  Language = ""
	Chinese Language = "zh-CN"
	English Language = "en"
)

// Preference normalizes the values stored by Settings.
func Preference(language Language) Language {
	switch language {
	case Chinese, English:
		return language
	default:
		return System
	}
}

func Resolve(setting Language) Language {
	if language := Preference(setting); language != System {
		return language
	}
	return resolve(setting, tango.Preferred())
}

func resolve(setting Language, preferred []string) Language {
	if language := Preference(setting); language != System {
		return language
	}
	if len(preferred) != 0 {
		base, _, _ := strings.Cut(tango.Canonical(preferred[0]), "-")
		if base == "zh" {
			return Chinese
		}
	}
	return English
}

// SetCurrent updates the window process and Tango's built-in component strings.
func SetCurrent(setting Language) {
	tango.SetLocale(string(Resolve(setting)))
}

func Current() Language {
	return resolve(System, []string{tango.Locale()})
}

// Text and Count are convenience functions for the window process.
func Text(key string, args ...any) string { return T(Current(), key, args...) }
func Count(key string, count int, args ...any) string {
	return N(Current(), key, count, args...)
}
