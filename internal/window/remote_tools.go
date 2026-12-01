package window

import (
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/sys/dialog"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

type remoteFileView struct {
	directory *ipc.Directory
	preview   *ipc.FilePreview
	path      string
	transfer  []ipc.FileTransfer
	nextPoll  time.Time
	err       string
}

func (w *Window) remoteToolsAvailable() bool {
	return w.client != nil && w.client.Welcome.Capabilities&ipc.RemoteToolsV1 != 0
}

func (w *Window) isRemoteInspectionTab() bool {
	tab := w.currentTab(w.state.Session(w.view.session))
	return tab != nil && tab.HostID != ""
}

func (w *Window) openRemoteTab(kind model.TabKind, relative []byte) {
	if !w.remoteToolsAvailable() {
		return
	}
	w.requestInspection("tabs:remote", ipc.Control{Op: "openRemoteTab", TabKind: kind, PaneID: w.view.pane, Inspect: ipc.InspectionRequest{Path: relative}}, func(reply inspectionReply) {
		if reply.err != nil {
			w.problem = reply.err.Error()
			return
		}
		if reply.state != nil {
			w.update(*reply.state)
		}
		w.activateTabLocally(reply.tabID)
	})
}

func (w *Window) loadSFTP() {
	w.requestInspection("sftp:list", ipc.Control{Op: "remoteFileList"}, func(reply inspectionReply) {
		files := &w.inspection.remoteFiles
		if reply.err != nil {
			files.err = reply.err.Error()
			return
		}
		files.err = ""
		files.directory = reply.data.Directory
	})
}

func (w *Window) sftpPreview(name string) {
	files := &w.inspection.remoteFiles
	files.path, files.preview = name, nil
	w.requestInspection("sftp:read", ipc.Control{Op: "remoteFileRead", Inspect: ipc.InspectionRequest{Path: []byte(name)}}, func(reply inspectionReply) {
		if reply.err != nil {
			files.err = reply.err.Error()
			return
		}
		files.err = ""
		files.preview = reply.data.File
	})
}

func (w *Window) sftpTransfer(op, name string, request ipc.RemoteTool) {
	key := "sftp:transfer"
	if op != "remoteTransferList" {
		key += ":" + op + ":" + name + ":" + request.LocalPath
	}
	w.requestInspection(key, ipc.Control{Op: op, Name: name, RemoteTool: request}, func(reply inspectionReply) {
		files := &w.inspection.remoteFiles
		if reply.err != nil {
			files.err = reply.err.Error()
			return
		}
		if op == "remoteTransferList" {
			for _, job := range reply.transfers {
				if job.Direction != "upload" || job.State != "complete" {
					continue
				}
				if !slices.ContainsFunc(files.transfer, func(old ipc.FileTransfer) bool { return old.ID == job.ID && old.State == "complete" }) {
					w.loadSFTP()
					break
				}
			}
			files.transfer = reply.transfers
		}
	})
}

func (w *Window) selectSFTPTransfer(direction, name string) {
	if w.manager == nil {
		return
	}
	w.manager.app.Post(func() {
		request := ipc.RemoteTool{Direction: direction}
		if direction == "upload" {
			local, err := dialog.Open(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: "选择上传文件"})
			if err != nil || len(local) == 0 {
				return
			}
			request.LocalPath = local[0]
			request.Path = []byte(filepath.Base(local[0]))
		} else {
			local, err := dialog.Save(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: "保存远程文件"})
			if err != nil || local == "" {
				return
			}
			request.LocalPath = local
			request.Path = []byte(name)
		}
		w.sftpTransfer("remoteTransferStart", "", request)
	})
}

func (w *Window) remoteFilesPage(c *ui.Context) {
	files := &w.inspection.remoteFiles
	now := c.Now()
	if !now.Before(files.nextPoll) && w.inspection.requests["sftp:transfer"] == nil {
		files.nextPoll = now.Add(650 * time.Millisecond)
		w.sftpTransfer("remoteTransferList", "", ipc.RemoteTool{})
	}
	if w.inspection.requests["sftp:transfer"] == nil {
		c.WakeAt(files.nextPoll)
	}
	ui.Row(c, func() {
		ui.Text(c, inspectLabel(w.inspection.directory)).Secondary().Layout(layout.Fill())
		if ui.Button(c, "上传文件").Small().Clicked() {
			w.selectSFTPTransfer("upload", "")
		}
		if ui.Button(c, "刷新").Small().Clicked() {
			w.loadSFTP()
		}
	}, layout.Middle(), layout.Gap(8), layout.PadVH(4, 10))
	if files.err != "" {
		inspectionEmpty(c, files.err)
	}
	w.inspectionSplit(c, func() {
		drop := ui.DropZone(c, func(over bool) {
			if over {
				inspectionEmpty(c, "松开以上传文件")
			}
			ui.Scroll(c, func() {
				if files.directory == nil {
					inspectionEmpty(c, "正在读取远程目录…")
					return
				}
				for _, entry := range files.directory.Entries {
					name := string(entry.Name)
					ui.Row(c, func() {
						item := ui.Button(c, inspectLabel(name)).Small().Text()
						if entry.Dir {
							item.Icon(lucide.Folder)
						} else {
							item.Icon(lucide.File)
						}
						if item.Clicked() {
							if entry.Dir {
								w.openRemoteTab(model.SFTPTab, entry.Name)
							} else {
								w.sftpPreview(name)
							}
						}
						if !entry.Dir && ui.Button(c, "下载").Small().Text().Clicked() {
							w.selectSFTPTransfer("download", name)
						}
					}, layout.Gap(7), layout.Middle())
				}
			}, layout.Fill())
		}).Layout(layout.Fill()).A11yLabel("拖放文件上传")
		if dropped := drop.Dropped(); len(dropped) != 0 {
			for _, local := range dropped {
				w.sftpTransfer("remoteTransferStart", "", ipc.RemoteTool{Direction: "upload", LocalPath: local, Path: []byte(filepath.Base(local))})
			}
		}
	}, func() {
		ui.Column(c, func() {
			if files.preview != nil {
				ui.Text(c, inspectLabel(files.path))
				if files.preview.Binary {
					if img := decodeFileImage(files.preview); img != nil {
						ui.Image(c, img).Layout(layout.MaxW(420), layout.MaxH(250))
					} else {
						inspectionEmpty(c, "二进制文件")
					}
				} else {
					ui.Scroll(c, func() { ui.Text(c, string(files.preview.Data)).Size(12) }, layout.Grow(1), layout.MinH(0))
				}
			}
			ui.Text(c, "传输队列")
			ui.Scroll(c, func() {
				for _, job := range files.transfer {
					ui.Row(c, func() {
						state := map[string]string{"queued": "等待", "running": "传输中", "cancelled": "已取消", "failed": "失败", "complete": "已完成"}[job.State]
						ui.Text(c, inspectLabel(path.Base(job.Path))+" · "+state+" "+strconv.FormatInt(job.Bytes, 10)+"/"+strconv.FormatInt(job.Total, 10)).Secondary()
						if job.Error != "" {
							ui.Text(c, job.Error).Secondary()
						}
						switch job.State {
						case "running", "queued":
							if ui.Button(c, "取消").Small().Clicked() {
								w.sftpTransfer("remoteTransferCancel", job.ID, ipc.RemoteTool{})
							}
						case "failed", "cancelled":
							if ui.Button(c, "重试").Small().Clicked() {
								w.sftpTransfer("remoteTransferRetry", job.ID, ipc.RemoteTool{})
							}
						}
					}, layout.Gap(6), layout.Middle())
				}
			}, layout.MaxH(180))
		}, layout.Fill(), layout.Gap(8), layout.Pad(10))
	})
}

type forwardView struct {
	open                 bool
	rule                 model.SSHForward
	bindPort, targetPort string
	rules                []model.SSHForward
}

func (w *Window) forwardPanel(c *ui.Context) {
	f := &w.forward
	if !f.open {
		return
	}
	ui.Column(c, func() {
		ui.Row(c, func() {
			ui.Text(c, "SSH 端口转发")
			if ui.Button(c, "关闭").Small().Text().Clicked() {
				f.open = false
			}
		}, layout.Gap(8), layout.Middle())
		for _, rule := range f.rules {
			ui.Row(c, func() {
				description := rule.Kind + " · " + rule.BindHost + ":" + strconv.Itoa(rule.BindPort)
				if rule.Kind != "D" {
					description += " → " + rule.TargetHost + ":" + strconv.Itoa(rule.TargetPort)
				}
				ui.Text(c, description)
				if rule.Saved {
					ui.Tag(c, "已保存").Color("outline")
				} else {
					ui.Text(c, "本次连接").Secondary()
				}
				if rule.Error != "" {
					ui.Text(c, rule.Error).Secondary()
				}
				if rule.Paused || rule.Error != "" {
					if ui.Button(c, "启用").Small().Clicked() {
						w.runForward("sshForwardStart", rule)
					}
				} else if ui.Button(c, "暂停").Small().Clicked() {
					w.runForward("sshForwardPause", rule)
				}
				if ui.Button(c, "移除").Small().Text().Clicked() {
					w.runForward("sshForwardStop", rule)
				}
			}, layout.Gap(8))
		}
		if pick := ui.Dropdown(c, []ui.MenuItem{{Key: "L", Label: "本地"}, {Key: "R", Label: "远程"}, {Key: "D", Label: "动态 SOCKS5"}}).Trigger(ui.TriggerClick).Body(func() { ui.Button(c, f.rule.Kind).Small() }).Clicked(); pick != "" {
			f.rule.Kind = pick
		}
		ui.Row(c, func() {
			ui.Input(c, &f.rule.BindHost).Placeholder("127.0.0.1").A11yLabel("监听地址").Changed()
			ui.Input(c, &f.bindPort).Placeholder("监听端口").Changed()
			if f.rule.Kind != "D" {
				ui.Input(c, &f.rule.TargetHost).Placeholder("目标主机").Changed()
				ui.Input(c, &f.targetPort).Placeholder("目标端口").Changed()
			}
		}, layout.Gap(6))
		ui.Row(c, func() {
			ui.Switch(c, &f.rule.Saved).A11yLabel("保存到主机").Changed()
			ui.Text(c, "保存到主机")
			if ui.Button(c, "启动转发").Small().Clicked() {
				f.rule.BindPort, _ = strconv.Atoi(f.bindPort)
				f.rule.TargetPort, _ = strconv.Atoi(f.targetPort)
				f.rule.ID = ""
				w.runForward("sshForwardStart", f.rule)
			}
		}, layout.Gap(8), layout.Middle())
	}, layout.Pad(10), layout.Gap(5)).Bg(c.Theme.BgContainer)
}

func (w *Window) runForward(op string, rule model.SSHForward) {
	w.call(ipc.Control{Op: op, SessionID: w.view.session, TabID: w.view.tab, PaneID: w.view.pane, ForwardRule: rule}, func(reply ipc.Result) {
		w.forward.rules = reply.ForwardRules
	})
}

func (w *Window) showForwards() {
	if !w.forward.open {
		w.forward.rule.Kind = "L"
	}
	w.forward.open = !w.forward.open
	if w.forward.open {
		w.runForward("sshForwardList", model.SSHForward{})
	}
}
