package model

import (
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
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
		return errors.New("请输入主机名称")
	}
	if err := h.validateTransfer(); err != nil {
		return err
	}
	if !h.HasSSH() {
		if protocol := h.TransferConfig().Protocol; protocol != FTP && protocol != FTPS || h.JumpID != "" || len(h.ForwardRules) != 0 {
			return errors.New("请配置 SSH 或 FTP 主机")
		}
		return nil
	}
	if h.Host == "" || h.User == "" ||
		strings.ContainsAny(h.Host, " \t\r\n\x00/") || strings.ContainsAny(h.User, " \t\r\n\x00") ||
		h.Port < 1 || h.Port > 65535 || h.JumpID == h.ID || strings.ContainsRune(h.DefaultDir, 0) {
		return errors.New("请检查主机名、用户名和端口")
	}
	if h.Color != "" {
		if len(h.Color) != 7 || h.Color[0] != '#' {
			return errors.New("主机颜色必须为六位 RGB 十六进制色值")
		}
		if _, err := hex.DecodeString(h.Color[1:]); err != nil {
			return errors.New("主机颜色必须为六位 RGB 十六进制色值")
		}
	}
	switch h.Auth {
	case "agent", "password", "interactive":
	case "key":
		if !filepath.IsAbs(h.IdentityFile) {
			return errors.New("请选择私钥的绝对路径")
		}
	default:
		return errors.New("请选择 SSH 认证方式")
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
		return errors.New("检查转发的监听地址和端口")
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
	return errors.New("检查转发的类型、目标地址和端口")
}
