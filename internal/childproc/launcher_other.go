//go:build !windows

package childproc

// Launcher returns path and args unchanged: only Windows needs to look
// through launchers.
func Launcher(path string, args, _ []string) (string, []string) { return path, args }

// MissingProgram reports nothing: only Windows needs to look through
// launchers.
func MissingProgram(string, []string) string { return "" }
