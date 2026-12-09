package model

import (
	"encoding/hex"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

type SSHHost struct {
	DefaultDir                        string       `json:",omitempty"`
	TerminalScheme                    string       `json:"terminalScheme,omitempty"`
	Color                             string       `json:"color,omitempty"`
	Production                        bool         `json:"production,omitempty"`
	ForwardRules                      []SSHForward `json:",omitempty"`
	ID, Name, Host, User              string
	Port                              int
	Auth, IdentityFile, JumpID, SOCKS string
	Legacy, IntegrateShell            bool
	DisableReconnect                  bool                `json:",omitempty"`
	FileTransfer                      *FileTransferConfig `json:"fileTransfer,omitempty"`
}

func (h SSHHost) Validate() error {
	if h.ID == "" || strings.TrimSpace(h.Name) == "" {
		return i18n.NewError("backend.hostNameRequired")
	}
	if err := h.validateTransfer(); err != nil {
		return err
	}
	if !h.HasSSH() {
		if protocol := h.TransferConfig().Protocol; protocol != FTP && protocol != FTPS || h.JumpID != "" || len(h.ForwardRules) != 0 {
			return i18n.NewError("backend.hostProtocolRequired")
		}
		return nil
	}
	if h.Host == "" || h.User == "" ||
		strings.ContainsAny(h.Host, " \t\r\n\x00/") || strings.ContainsAny(h.User, " \t\r\n\x00") ||
		h.Port < 1 || h.Port > 65535 || h.JumpID == h.ID || strings.ContainsRune(h.DefaultDir, 0) {
		return i18n.NewError("backend.hostConnectionInvalid")
	}
	if h.Color != "" {
		if len(h.Color) != 7 || h.Color[0] != '#' {
			return i18n.NewError("backend.hostColorInvalid")
		}
		if _, err := hex.DecodeString(h.Color[1:]); err != nil {
			return i18n.NewError("backend.hostColorInvalid")
		}
	}
	switch h.Auth {
	case "agent", "password", "interactive":
	case "key":
		if !filepath.IsAbs(h.IdentityFile) {
			return i18n.NewError("backend.privateKeyPathRequired")
		}
	default:
		return i18n.NewError("backend.sshAuthMethodRequired")
	}
	return nil
}

func (s State) SSHHost(id string) *SSHHost {
	for _, host := range s.SSHHosts {
		if host.ID == id {
			return &host
		}
	}
	return nil
}

type SSHStatus struct {
	Stage, Message string
	PromptID       uint64
	Questions      []string
}

type SSHForward struct {
	ID, Kind, BindHost, TargetHost string
	BindPort, TargetPort           int
	Saved                          bool
	Paused                         bool   `json:",omitempty"`
	Error                          string `json:",omitempty"`
}

func (rule SSHForward) Validate() error {
	if rule.ID == "" || rule.BindPort < 1 || rule.BindPort > 65535 ||
		strings.ContainsAny(rule.BindHost, "\x00\r\n \t/") {
		return i18n.NewError("backend.forwardListenInvalid")
	}
	switch rule.Kind {
	case "D":
		return nil
	case "L", "R":
		if rule.TargetPort > 0 && rule.TargetPort <= 65535 && rule.TargetHost != "" &&
			!strings.ContainsAny(rule.TargetHost, "\x00\r\n \t/") {
			return nil
		}
	}
	return i18n.NewError("backend.forwardTargetInvalid")
}
