package i18n

import "strings"

type messageError struct {
	key   string
	args  []any
	cause error
}

// ErrorVersions carries localized diagnostics across a process boundary.
type ErrorVersions struct {
	Original string
	English  string `json:",omitempty"`
}

func Versions(err error) ErrorVersions {
	if err == nil {
		return ErrorVersions{}
	}
	original := err.Error()
	english := ErrorText(English, err)
	if english == original {
		english = ""
	}
	return ErrorVersions{Original: original, English: english}
}

func (e ErrorVersions) Error() string { return e.Original }

func NewError(key string, args ...any) error {
	return WrapError(nil, key, args...)
}

func WrapError(cause error, key string, args ...any) error {
	return &messageError{key: key, args: args, cause: cause}
}

func (e *messageError) Error() string { return ErrorText(Chinese, e) }
func (e *messageError) Unwrap() error { return e.cause }

// ErrorText translates application errors while retaining opaque diagnostics.
func ErrorText(language Language, err error) string {
	switch e := err.(type) {
	case nil:
		return ""
	case ErrorVersions:
		if e.English != "" && Resolve(language) == English {
			return e.English
		}
		return e.Original
	case *messageError:
		args := make([]any, len(e.args))
		copy(args, e.args)
		for i := 1; i < len(args); i += 2 {
			if cause, ok := args[i].(error); ok {
				args[i] = ErrorText(language, cause)
			}
		}
		return T(language, e.key, args...)
	case interface{ Unwrap() []error }:
		// errors.Join uses newline separators. Preserve custom wrapper text.
		parts := e.Unwrap()
		raw, translated := make([]string, len(parts)), make([]string, len(parts))
		for i, part := range parts {
			raw[i], translated[i] = part.Error(), ErrorText(language, part)
		}
		if err.Error() == strings.Join(raw, "\n") {
			return strings.Join(translated, "\n")
		}
		return err.Error()
	case interface{ Unwrap() error }:
		original := err.Error()
		if cause := e.Unwrap(); cause != nil {
			raw := cause.Error()
			if translated := ErrorText(language, cause); raw != "" && translated != raw {
				return strings.Replace(original, raw, translated, 1)
			}
		}
		return original
	default:
		return e.Error()
	}
}
