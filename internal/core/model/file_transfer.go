package model

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

const (
	SFTP = "sftp"
	FTP  = "ftp"
	FTPS = "ftps-explicit"
)

type FileTransferConfig struct {
	Enabled       bool   `json:"enabled"`
	Protocol      string `json:"protocol"`
	Host          string `json:"host,omitempty"`
	User          string `json:"user,omitempty"`
	Port          int    `json:"port,omitempty"`
	UseSSH        bool   `json:"useSSH,omitempty"`
	TLSServerName string `json:"tlsServerName,omitempty"`
}

func (h SSHHost) HasSSH() bool { return h.Host != "" }

func (h SSHHost) TransferConfig() FileTransferConfig {
	if h.FileTransfer == nil {
		return FileTransferConfig{Enabled: true, Protocol: SFTP}
	}
	config := *h.FileTransfer
	if config.Protocol == "" {
		config.Protocol = SFTP
	}
	return config
}

func (h SSHHost) validateTransfer() error {
	f := h.TransferConfig()
	switch f.Protocol {
	case SFTP:
		if f.Enabled && !h.HasSSH() {
			return i18n.NewError("backend.sftpNeedsSSH")
		}
	case FTP, FTPS:
		if f.UseSSH && !h.HasSSH() {
			return i18n.NewError("backend.ftpBastionNeedsSSH")
		}
		if f.Enabled && (f.Host == "" || f.User == "" || f.Port < 1 || f.Port > 65535 ||
			strings.ContainsAny(f.Host, " \t\r\n\x00/[]") || strings.ContainsAny(f.User, "\r\n\x00") ||
			strings.ContainsAny(f.TLSServerName, " \t\r\n\x00/")) {
			return i18n.NewError("backend.ftpConnectionInvalid")
		}
	default:
		return i18n.NewError("backend.fileProtocolRequired")
	}
	return nil
}

// CredentialID binds the saved login to the FTP server and account.
func (f FileTransferConfig) CredentialID(hostID string) string {
	identity := fmt.Sprintf("%q:%q:%d:%q:%q:%t", f.Protocol, f.Host, f.Port, f.User, f.TLSServerName, f.UseSSH)
	return fmt.Sprintf("%s/ftp/%x", hostID, sha256.Sum256([]byte(identity)))
}
