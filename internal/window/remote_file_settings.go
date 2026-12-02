package window

import (
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

const ftpWarning = "FTP 未加密，FTP 服务器连接上的用户名、密码和文件会以明文传输。"

func fileProtocolName(protocol string) string {
	switch protocol {
	case model.FTP:
		return "FTP"
	case model.FTPS:
		return "显式 FTPS"
	default:
		return "SFTP"
	}
}

func ftpPlaintextWarning(c *ui.Context) {
	ui.Text(c, ftpWarning).Color(c.Theme.Warning.Text).Size(12).Layout(layout.PadVH(5, 10))
}

func (w *Window) sshFileSettings(c *ui.Context) {
	f := &w.sshForm
	config := &f.fileConfig
	protocols := []ui.MenuItem{
		{Key: model.SFTP, Label: "SFTP"},
		{Key: model.FTP, Label: "FTP"},
		{Key: model.FTPS, Label: "显式 FTPS"},
	}
	sshDraftCard(c,
		func() {
			sshDraftRow(c, "启用文件传输", "", func() {
				if ui.Switch(c, &config.Enabled).A11yLabel("启用文件传输").Changed() {
					f.fileChanged = true
				}
			})
		},
		func() {
			sshDraftRow(c, "协议", "", func() {
				if choice := sshChoice(c, "文件传输协议", fileProtocolName(config.Protocol), protocols, !config.Enabled); choice != "" {
					config.Protocol, f.fileChanged = choice, true
				}
			})
		},
	)
	if !config.Enabled {
		ui.Text(c, "启用后可从主机或终端菜单打开远程文件。").Secondary().Layout(layout.Pad(8))
		return
	}
	if config.Protocol == model.SFTP {
		ui.Text(c, "沿用此主机的 SSH 连接和认证。").Secondary().Layout(layout.Pad(8))
		return
	}
	if config.Protocol == model.FTP {
		ftpPlaintextWarning(c)
	}
	disabled := !config.Enabled
	sshDraftCard(c,
		sshInputRow(c, "FTP 主机", "", "ftp.example.org", &config.Host, disabled, false),
		sshInputRow(c, "FTP 端口", "", "21", &f.ftpPort, disabled, false),
		sshInputRow(c, "FTP 用户名", "", "用户名", &config.User, disabled, false),
		sshInputRow(c, "FTP 密码", "保存到系统钥匙串", "留空则不更新", &f.ftpSecret, disabled, true),
		func() {
			sshDraftRow(c, "通过当前 SSH 连接作为堡垒机", "控制和被动数据连接经 SSH 转发", func() {
				ui.Switch(c, &config.UseSSH).A11yLabel("通过当前 SSH 连接作为堡垒机").Disabled(!f.host.HasSSH()).Changed()
			})
		},
	)
	if config.Protocol == model.FTPS {
		sshDraftCard(c, sshInputRow(c, "TLS 服务器名称", "留空时使用 FTP 主机名", "证书中的主机名", &config.TLSServerName, disabled, false))
	}
	ui.Text(c, "使用被动模式").Secondary().Layout(layout.Pad(8))
}
