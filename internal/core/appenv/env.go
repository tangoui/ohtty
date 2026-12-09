package appenv

import "strings"

func Value(lookup func(string) (string, bool), name string) string {
	if value, ok := lookup("OHTTY_" + name); ok {
		return value
	}
	value, _ := lookup("OHSSH_" + name)
	return value
}

func FromList(env []string, name string) string {
	return Value(func(key string) (string, bool) {
		for i := len(env) - 1; i >= 0; i-- {
			if value, ok := strings.CutPrefix(env[i], key+"="); ok {
				return value, true
			}
		}
		return "", false
	}, name)
}
