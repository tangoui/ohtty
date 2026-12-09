package window

import (
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

func fileProtocolName(protocol string) string {
	switch protocol {
	case model.FTP:
		return "FTP"
	case model.FTPS:
		return i18n.Text("remote.explicitFTPS")
	default:
		return "SFTP"
	}
}

func ftpPlaintextWarning(c *ui.Context) {
	ui.Text(c, i18n.Text("remote.ftpWarning")).Color(c.Theme.Warning.Text).Size(12).Layout(layout.PadVH(5, 10))
}

func (w *Window) sshFileSettings(c *ui.Context) {
	f := &w.sshForm
	config := &f.fileConfig
	protocols := []ui.MenuItem{
		{Key: model.SFTP, Label: "SFTP"},
		{Key: model.FTP, Label: "FTP"},
		{Key: model.FTPS, Label: i18n.Text("remote.explicitFTPS")},
	}
	sshDraftCard(c,
		func() {
			sshDraftRow(c, i18n.Text("remote.enableFileTransfer"), "", func() {
				if ui.Switch(c, &config.Enabled).A11yLabel(i18n.Text("remote.enableFileTransfer")).Changed() {
					f.fileChanged = true
				}
			})
		},
		func() {
			sshDraftRow(c, i18n.Text("remote.protocol"), "", func() {
				if choice := sshChoice(c, i18n.Text("remote.fileTransferProtocol"), fileProtocolName(config.Protocol), protocols, !config.Enabled); choice != "" {
					config.Protocol, f.fileChanged = choice, true
				}
			})
		},
	)
	if !config.Enabled {
		ui.Text(c, i18n.Text("remote.fileTransferMenuHint")).Secondary().Layout(layout.Pad(8))
		return
	}
	if config.Protocol == model.SFTP {
		ui.Text(c, i18n.Text("remote.reuseSSHConnection")).Secondary().Layout(layout.Pad(8))
		return
	}
	if config.Protocol == model.FTP {
		ftpPlaintextWarning(c)
	}
	disabled := !config.Enabled
	sshDraftCard(c,
		sshInputRow(c, i18n.Text("remote.ftpHost"), "", "ftp.example.org", &config.Host, disabled, false),
		sshInputRow(c, i18n.Text("remote.ftpPort"), "", "21", &f.ftpPort, disabled, false),
		sshInputRow(c, i18n.Text("remote.ftpUsername"), "", i18n.Text("remote.username"), &config.User, disabled, false),
		sshInputRow(c, i18n.Text("remote.ftpPassword"), i18n.Text("remote.saveToKeychain"), i18n.Text("remote.blankKeepsValue"), &f.ftpSecret, disabled, true),
		func() {
			sshDraftRow(c, i18n.Text("remote.useSSHBastion"), i18n.Text("remote.ftpTunnelHint"), func() {
				ui.Switch(c, &config.UseSSH).A11yLabel(i18n.Text("remote.useSSHBastion")).Disabled(!f.host.HasSSH()).Changed()
			})
		},
	)
	if config.Protocol == model.FTPS {
		sshDraftCard(c, sshInputRow(c, i18n.Text("remote.tlsServerName"), i18n.Text("remote.defaultTLSServerName"), i18n.Text("remote.certificateHostname"), &config.TLSServerName, disabled, false))
	}
	ui.Text(c, i18n.Text("remote.passiveMode")).Secondary().Layout(layout.Pad(8))
}
