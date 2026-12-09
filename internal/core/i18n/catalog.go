package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"strings"

	tango "github.com/tangoui/tango/i18n"
)

//go:embed locales/*.json
var files embed.FS

var catalogs = loadCatalogs(files)

type message struct {
	text  string
	forms map[string]string
}

func (m message) plural(language Language, count int) string {
	text, ok := m.forms[tango.PluralCategory(string(language), count)]
	if ok {
		return text
	}
	return m.other()
}

func (m message) other() string {
	if m.forms != nil {
		return m.forms["other"]
	}
	return m.text
}

func loadCatalogs(fsys fs.FS) map[Language]map[string]message {
	catalogs := map[Language]map[string]message{Chinese: {}, English: {}}
	for lang, catalog := range catalogs {
		paths, err := fs.Glob(fsys, "locales/*."+string(lang)+".json")
		if err != nil {
			panic(err)
		}
		for _, path := range paths {
			data, err := fs.ReadFile(fsys, path)
			if err != nil {
				panic(err)
			}
			var values map[string]json.RawMessage
			if err := json.Unmarshal(data, &values); err != nil {
				panic(fmt.Errorf("%s: %w", path, err))
			}
			for key, raw := range values {
				if _, exists := catalog[key]; exists {
					panic(fmt.Sprintf("%s: duplicate message %q", path, key))
				}
				var m message
				if err := json.Unmarshal(raw, &m.text); err != nil {
					if err := json.Unmarshal(raw, &m.forms); err != nil || m.forms["other"] == "" {
						panic(fmt.Sprintf("%s: invalid message %q", path, key))
					}
				}
				catalog[key] = m
			}
		}
	}
	return catalogs
}

func lookup(language Language, key string) (message, Language) {
	lang := Resolve(language)
	if m, ok := catalogs[lang][key]; ok {
		return m, lang
	}
	if m, ok := catalogs[English][key]; ok {
		return m, English
	}
	return message{text: key}, lang
}

// T formats a message in the requested language using name/value argument pairs.
func T(language Language, key string, args ...any) string {
	m, _ := lookup(language, key)
	return format(m.other(), args)
}

// N formats a plural message and supplies the count argument.
func N(language Language, key string, count int, args ...any) string {
	m, lang := lookup(language, key)
	return format(m.plural(lang, count), append([]any{"count", count}, args...))
}

var placeholder = regexp.MustCompile(`\{[a-zA-Z][a-zA-Z0-9_]*\}`)

func format(text string, args []any) string {
	if len(args) == 0 || !strings.Contains(text, "{") {
		return text
	}
	return placeholder.ReplaceAllStringFunc(text, func(token string) string {
		name := token[1 : len(token)-1]
		for i := 0; i+1 < len(args); i += 2 {
			if args[i] == name {
				return fmt.Sprint(args[i+1])
			}
		}
		return token
	})
}
