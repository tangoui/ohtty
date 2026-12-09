package window

import (
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui/icon/lucide"
)

func pickerSSHHostRows(hosts []model.SSHHost, query string, remoteTools bool) []agentPickerRow {
	var rows []agentPickerRow
	for _, host := range hosts {
		label, address := "SSH · "+host.Name, host.User+"@"+host.Host
		if !host.HasSSH() {
			config := host.TransferConfig()
			if !remoteTools || !config.Enabled {
				continue
			}
			protocol := fileProtocolName(config.Protocol)
			if config.Protocol == model.FTPS {
				protocol = i18n.Text("picker.explicitFTPS")
			}
			label, address = protocol+" · "+host.Name, config.User+"@"+config.Host
		}
		if strings.Contains(strings.ToLower(label+" "+address), query) {
			rows = append(rows, agentPickerRow{key: "ssh:" + host.ID, label: label, detail: address, icon: lucide.Server, sshHost: host.ID})
		}
	}
	return rows
}
