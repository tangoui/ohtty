package model

import (
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

const OrcaBundleID = "com.stablyai.orca"

// TerminalHost contains only identifiers needed to reopen an external terminal.
type TerminalHost struct {
	BundleID       string `json:",omitempty"`
	Program        string `json:",omitempty"`
	SessionID      string `json:",omitempty"`
	ITermSessionID string `json:",omitempty"`
	OrcaTerminal   string `json:",omitempty"`
	OrcaSession    string `json:",omitempty"`
	OrcaHost       bool   `json:",omitempty"`
	OrcaWorkspace  string `json:",omitempty"`
	TTY            string `json:",omitempty"`
	CWD            string `json:",omitempty"`
}

func (h TerminalHost) Orca() bool {
	return h.OrcaHost || strings.EqualFold(h.BundleID, OrcaBundleID) || strings.EqualFold(h.Program, "orca") ||
		h.OrcaTerminal != "" || h.OrcaSession != "" || h.OrcaWorkspace != ""
}

var ttyPattern = regexp.MustCompile(`^/dev/(tty[a-zA-Z0-9]+|pts/[0-9]+)$`)

func (h TerminalHost) Validated() TerminalHost {
	marker := func(value string) string {
		if len(value) > 255 || strings.IndexFunc(value, func(r rune) bool {
			return r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._-:/", r))
		}) >= 0 {
			return ""
		}
		return value
	}
	h.BundleID, h.Program = marker(h.BundleID), marker(h.Program)
	h.SessionID, h.ITermSessionID = marker(h.SessionID), marker(h.ITermSessionID)
	h.OrcaTerminal, h.OrcaSession, h.OrcaWorkspace = marker(h.OrcaTerminal), marker(h.OrcaSession), marker(h.OrcaWorkspace)
	if len(h.TTY) > 64 || !ttyPattern.MatchString(h.TTY) {
		h.TTY = ""
	}
	if len(h.CWD) > 4096 || !filepath.IsAbs(h.CWD) || strings.IndexFunc(h.CWD, unicode.IsControl) >= 0 {
		h.CWD = ""
	}
	return h
}
