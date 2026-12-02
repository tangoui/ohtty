package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/hookconfig"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
)

func TestBusyDrawerIgnoresOutsideClick(t *testing.T) {
	w := &Window{}
	for _, tc := range []struct {
		name       string
		draw       func(*ui.Context)
		open, busy *bool
	}{
		{"添加主机", w.sshHostDrawer, &w.sshForm.open, &w.sshForm.busy},
		{"导入 SSH 配置", w.sshImportDrawer, &w.sshSettings.importOpen, &w.sshSettings.importLoading},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w.beginSSHHost(model.SSHHost{})
			*tc.open, *tc.busy = true, true
			d := overlayTestDriver(tc.draw)
			d.Settle()
			d.Click(geom.Pt(20, 35))
			d.Key(input.KeyEscape, 0)
			if !*tc.open || !*tc.busy {
				t.Fatal("dismissal interrupted an active request")
			}
			*tc.busy = false
			d.Frame()
			d.Click(geom.Pt(20, 35))
			if *tc.open {
				t.Fatal("drawer stayed open after the request finished")
			}
		})
	}
}

func TestHostForwardDraftDismiss(t *testing.T) {
	w := &Window{}
	w.beginSSHHost(model.SSHHost{})
	draw := overlayTestDriver(w.sshHostDrawer)
	fields := sshForwardFields{rule: model.SSHForward{Kind: "L", BindHost: "127.0.0.1"}}
	w.sshForm.forward = &sshForwardDraft{sshForwardFields: fields, initial: fields}
	draw.Settle()
	draw.Click(geom.Pt(20, 35))
	if w.sshForm.open {
		t.Fatal("opening a forward editor without changing it prevented dismissal")
	}

	w.beginSSHHost(model.SSHHost{})
	w.sshForm.forward = &sshForwardDraft{sshForwardFields: fields, initial: fields}
	w.sshForm.forward.bindPort = "8800"
	draw.Settle()
	draw.Click(geom.Pt(20, 35))
	if !w.sshForm.open || !w.sshForm.dismiss.confirm {
		t.Fatal("dismissal did not protect the unfinished forward draft")
	}
}

func TestPreviewAndRemoteFormDismiss(t *testing.T) {
	p := geom.Pt(20, 35)
	w := &Window{manager: &Manager{profile: ipc.Profile{Scope: "fixture"}}}
	w.hookPreview, w.hookDiff = true, "fixture diff"
	w.hookChanges = []hookconfig.Change{{}}
	d := overlayTestDriver(w.hookPreviewDialog)
	d.Settle()
	d.Click(p)
	if !w.hookPreview || !w.hookPreviewDismiss.confirm {
		t.Fatal("dismissing the hook preview discarded the staged change")
	}
	d.Click(p)
	if !w.hookPreview || w.hookPreviewDismiss.confirm {
		t.Fatal("dismissing the discard prompt did not return to the hook preview")
	}
	d.Key(input.KeyEscape, 0)
	if !w.hookPreviewDismiss.confirm {
		t.Fatal("Escape did not offer to discard the staged hook change")
	}
	if err := d.ClickLabel("放弃"); err != nil {
		t.Fatal(err)
	}
	if w.hookPreview {
		t.Fatal("discarding did not close the hook preview")
	}

	w.agentTools.confirm = true
	w.agentTools.plan = agent.ToolPlan{Title: "预览工具命令"}
	d = overlayTestDriver(w.renderAgentToolDialogs)
	d.Settle()
	d.Click(p)
	if w.agentTools.confirm {
		t.Fatal("outside click did not cancel the tool preview")
	}
	w.agentTools.confirm = true
	d.Settle()
	d.Key(input.KeyEscape, 0)
	if w.agentTools.confirm {
		t.Fatal("Escape did not cancel the tool preview")
	}

	w.beginRemoteFileAction("mkdir", ipc.DirectoryEntry{})
	d = overlayTestDriver(w.remoteFileActionModal)
	d.Settle()
	d.Click(p)
	a := &w.inspection.remoteFiles.action
	if a.open {
		t.Fatal("unchanged folder dialog stayed open")
	}
	w.beginRemoteFileAction("mkdir", ipc.DirectoryEntry{})
	a.value = "folder draft"
	d.Settle()
	d.Click(p)
	if !a.open || !a.dismiss.confirm {
		t.Fatal("dismissing the folder dialog did not protect the draft")
	}
	d.Key(input.KeyEscape, 0)
	if !a.open || a.dismiss.confirm || a.value != "folder draft" {
		t.Fatal("Escape from the discard confirmation did not preserve the draft")
	}
}

func TestContextMenuDismissDoesNotClickBackground(t *testing.T) {
	clicks := 0
	d := overlayTestDriver(func(c *ui.Context) {
		ui.Column(c, func() {
			btn := ui.Button(c, "background")
			if btn.Clicked() {
				clicks++
			}
			if point, ok := c.ContextMenuFor(btn.ID()); ok {
				contextMenuAt(c, btn.ID(), point.Add(geom.Pt(0, 40)), []ui.MenuItem{{Key: "choice", Label: "choice"}}, func(string) {})
			}
		}, layout.Pad(16))
		contextMenuBackdrop(c)
	})
	d.Settle()
	b, ok := d.A11yFind(a11y.RoleButton, "background")
	if !ok {
		t.Fatal("missing background control")
	}
	p := geom.Pt(b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2)
	d.RightClick(p)
	d.Settle()
	if _, ok := d.A11yFind(a11y.RoleMenuItem, "choice"); !ok {
		t.Fatal("context menu did not open")
	}
	d.Click(p)
	if _, ok := d.A11yFind(a11y.RoleMenuItem, "choice"); ok || clicks != 0 {
		t.Fatalf("context menu did not swallow the outside click, background clicks: %d", clicks)
	}
	d.RightClick(p)
	d.Settle()
	d.Key(input.KeyEscape, 0)
	if _, ok := d.A11yFind(a11y.RoleMenuItem, "choice"); ok {
		t.Fatal("Escape did not close the context menu")
	}
}

func overlayTestDriver(render func(*ui.Context)) *ui.Driver {
	return ui.NewDriver(render, ui.DriverOptions{Width: 900, Height: 600, Theme: workspaceTheme(false, nil), Accessibility: true})
}

func TestSidebarDropdownDismiss(t *testing.T) {
	w := &Window{}
	d := overlayTestDriver(w.page)
	d.Settle()
	click := func(name string) {
		t.Helper()
		b, ok := d.A11yFind(a11y.RoleButton, name)
		if !ok {
			t.Fatalf("missing button %q", name)
		}
		d.Click(geom.Pt(b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2))
		d.Settle()
	}
	click("侧栏更多操作")
	if _, ok := d.A11yFind(a11y.RoleMenuItem, "新建分组…"); !ok {
		t.Fatal("sidebar menu did not open")
	}
	click("命令面板")
	if w.paletteOpen {
		t.Fatal("dismissing the sidebar menu opened the command palette")
	}
	if _, ok := d.A11yFind(a11y.RoleMenuItem, "新建分组…"); ok {
		t.Fatal("outside click did not close the sidebar menu")
	}
	click("侧栏更多操作")
	d.Key(input.KeyEscape, 0)
	if _, ok := d.A11yFind(a11y.RoleMenuItem, "新建分组…"); ok {
		t.Fatal("Escape did not close the sidebar menu")
	}
}
