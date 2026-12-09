package window

import (
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

func (w *Window) page(c *ui.Context) {
	w.renderedAttentionPane = ""
	defer w.reportRenderedAttentionPane()
	defer func() {
		if w.pendingProblem != "" {
			ui.Notification(c, "error", i18n.Text("sidebar.operationError")).Description(w.pendingProblem).
				NoPause().Key("operation-error")
			w.pendingProblem = ""
		}
	}()
	defer contextMenuBackdrop(c)
	defer w.updateDialog(c)
	defer w.renderAttentionToast(c)
	defer w.aiApprovalCard(c)
	w.pollAIWorkspace()
	defer w.syncFSWatch(c)
	defer w.workspaceSaveAsDialog(c)
	defer w.workspaceLeaveDialog(c)
	w.syncTerminalPalettes(c.Theme.Dark)
	if w.settingsOpen {
		w.setMinimumWindowSize(minWindowWidth, minWindowHeight)
		w.settingsWorkspace(c)
		w.hookPreviewDialog(c)
		w.aiMCPPreviewDialog(c)
		w.codexHookTrustDialog(c)
		w.renderAgentToolDialogs(c)
		return
	}
	w.prepareSessionTitles()
	minimumContent, minimumHeight := w.workspaceMinimum()
	sidebar := paneSplit{name: i18n.Text("sidebar.sidebarWidth"), windowSized: true, firstMin: minSidebarWidth, secondMin: minimumContent,
		preferred: w.sidebarPixels(), initial: initialSidebarWidth, commit: w.setSidebarWidth}
	sidebarContent := func() { w.sidebar(c) }
	if w.sidebarCollapsed {
		sidebar.firstMin, sidebar.preferred, sidebar.fixed = 44, 44, true
		sidebarContent = func() { w.compactSidebar(c) }
	}
	w.setMinimumWindowSize(int(sidebar.firstMin+dividerSize+minimumContent), int(minimumHeight))
	sidebar.body(c, sidebarContent, func() {
		ui.Column(c, func() {
			session := w.tabbar(c)
			w.notificationPermissionHint(c)
			title := "ohtty"
			if session != nil {
				name, path := w.sessionTitle(*session), homePath(w.home, w.sessionDirectory(*session))
				title += " · " + inspectLabel(name)
				if path != name {
					title += " · " + inspectLabel(path)
				}
			}
			if w.surface != nil && w.windowTitle != title {
				w.windowTitle = title
				w.surface.SetTitle(title)
			}
			ui.Column(c, func() {
				w.customCreate(c)
				if session != nil && (w.client != nil || w.connectionProblem == "") {
					ui.Key(c, session.ID+"-content-"+w.inspection.page, func() { w.sessionContent(c, session) })
				} else {
					w.workspaceEmpty(c)
				}
			}, layout.Fill(), layout.MinW(0), layout.MinH(0), layout.Margin(geom.Insets{Right: 8, Bottom: 8, Left: 2})).
				Bg(workspaceCard(c.Theme)).Radius(10).Border(1, c.Theme.BorderSecondary).Clip()
		}, layout.Fill(), layout.MinW(0), layout.MinH(0))
	})
	w.closeSessionModal(c)
	w.renderAgentPicker(c)
	w.renderAgentToolDialogs(c)
	w.closeTabsDialog(c)
	w.closePaneDialog(c)
	w.codexIdentificationDialog(c)
	w.daemonQuitDialog(c)
	w.commandPalette(c)
	w.groupDialogs(c)
}

func (w *Window) workspaceMinimum() (width, height float32) {
	width = 320
	session := w.state.Session(w.view.session)
	if session == nil {
		return width, 0
	}
	root := session.Root
	if tab := w.currentTab(session); tab != nil {
		switch tab.Kind {
		case model.FilesTab, model.GitTab:
			return inspectionListMin + inspectionPreviewMin + dividerSize + 12, 0
		case model.SFTPTab:
			return remoteFileListMin + inspectionPreviewMin + dividerSize + 12, 0
		}
		root = tab.Root
	}
	if root != nil && root.PaneID == "" && w.view.maximized == "" {
		width = max(width, terminalSplitMinimum(root, model.Across)+24)
		height = terminalSplitMinimum(root, model.Down) + workspaceTitleHeight + 60
	}
	return width, height
}

func (w *Window) closeTabsDialog(c *ui.Context) {
	dialog := adaptiveModal(c, &w.closeTabsPrompt, i18n.Text("sidebar.confirmCloseTabs"), confirmWidth).OkText(i18n.Text("sidebar.close")).CancelText(i18n.Text("sidebar.cancel"))
	scrollModalBody(c, dialog, true, func() { ui.Text(c, i18n.Text("sidebar.closeTabsDescription")) })
	if dialog.Ok() {
		w.submitCloseTabs(w.closeTabSession, w.closeTabIDs, w.closeTabFallback)
		w.closeTabsPrompt = false
	}
}

func workspaceCard(th *theme.Theme) theme.Color {
	if th.Dark {
		return theme.Hex("#1a1a1a")
	}
	return th.BgContainer
}

func (w *Window) sessionContent(c *ui.Context, session *model.Session) {
	w.refreshSFTPBadges(c, session)
	tab := w.currentTab(session)
	if tab != nil && tab.Kind == model.ChatTab {
		w.chatPage(c, *tab)
		return
	}
	switch w.inspection.page {
	case string(model.SFTPTab):
		w.remoteFilesPage(c)
	case filesPage:
		w.filePage(c, session)
	case gitPage:
		w.gitPage(c)
	default:
		if tab != nil && tab.IsTerminal() {
			if !w.toolOperationHeader(c, tab) {
				w.terminalAgentHeader(c, session, tab)
			}
			if tab.Kind == model.SSHTab {
				w.forwardPanel(c)
			}
		}
		root := session.Root
		if tab != nil {
			root = tab.Root
		}
		if maximized := session.Pane(w.view.maximized); maximized != nil {
			w.pane(c, *maximized, "")
		} else if root != nil {
			titles := paneTitles(*session, root)
			if root.PaneID == "" {
				ui.Column(c, func() { w.layout(c, session, root, titles) },
					layout.Fill(), layout.MinW(0), layout.MinH(0), layout.Pad(6))
			} else {
				w.layout(c, session, root, titles)
			}
		}
	}
}

func (w *Window) workspaceEmpty(c *ui.Context) {
	if w.inspection.session != "" {
		w.inspection.reset()
		w.inspection.session = ""
	}
	ui.Column(c, func() {
		if w.client != nil {
			label := i18n.Text("sidebar.noSessions")
			if len(w.state.Sessions) > 0 {
				label = i18n.Text("sidebar.openSessionFromSidebar")
			}
			ui.Text(c, label).Secondary()
			if ui.Button(c, i18n.Text("sidebar.newLocalSession")).Primary().Clicked() {
				w.openCreate()
			}
		} else {
			ui.Text(c, backgroundServiceLabel(backgroundServiceAppearance(w.connection))).Secondary()
			if w.connectionProblem != "" {
				ui.Text(c, w.connectionProblem).Secondary().Layout(layout.MaxW(500), layout.MinW(0))
			}
			if ui.Button(c, i18n.Text("sidebar.retryConnection")).Small().Clicked() {
				select {
				case w.reconnect <- struct{}{}:
				default:
				}
			}
		}
	}, layout.Fill(), layout.Center(), layout.Gap(12), layout.Pad(16))
}

func (w *Window) layout(c *ui.Context, s *model.Session, n *model.Node, titles map[string]string) {
	if n.PaneID != "" {
		if pane := s.Pane(n.PaneID); pane != nil {
			w.pane(c, *pane, titles[pane.ID])
		}
		return
	}
	ui.Key(c, n.ID, func() {
		vertical := n.Direction == model.Down
		name := i18n.Text("sidebar.horizontalSplit")
		if vertical {
			name = i18n.Text("sidebar.verticalSplit")
		}
		ratio := n.Ratio
		if pending, ok := w.splitResizes[n.ID]; ok {
			ratio = pending.Ratio
		}
		split := paneSplit{name: name, vertical: vertical, proportional: true,
			firstMin: terminalSplitMinimum(n.First, n.Direction), secondMin: terminalSplitMinimum(n.Second, n.Direction),
			initial: .5, preferred: float32(ratio), commit: func(value float32) {
				if value != float32(ratio) {
					w.resizeTerminalSplit(s.ID, n, value)
				}
			}}
		split.body(c, func() { w.layout(c, s, n.First, titles) }, func() { w.layout(c, s, n.Second, titles) })
	})
}

func (w *Window) pane(c *ui.Context, pane model.Pane, title string) {
	ui.Key(c, pane.ID, func() {
		if pane.ViewKind != "" {
			w.aiInspectionPane(c, pane)
			return
		}
		session := w.state.Session(w.view.session)
		tab := w.currentTab(session)
		multiple := tab != nil && len(tab.Panes) > 1
		multi := multiple && w.view.maximized == ""
		focused := w.view.pane == pane.ID && multi
		host := w.state.SSHHost(w.paneSSHHost(pane.ID))
		production := host != nil && host.Production
		box := ui.Div(c, layout.Fill(), layout.MinW(0), layout.MinH(0))
		activity, aiActive := w.aiActivity(pane.ID, "")
		if multi || production || aiActive {
			border := terminalPaneBorder(c.Theme, focused)
			if production {
				border = theme.Hex("#dc2626")
			}
			if aiActive {
				border = aiActivityColor(c.Theme.Dark)
			}
			box.Bg(workspaceCard(c.Theme)).Radius(7).Clip().PaintOver(func(list *paint.List, bounds geom.Rect) {
				list.Stroke(bounds.Inset(geom.All(.5)), geom.Rad(6.5), 1, border)
			})
		}
		at, known := c.Pointer()
		bounds := box.Rect()
		hovered := known && bounds.Contains(at)
		headerHovered := hovered && at.Y < bounds.Y+26
		cornerHovered := hovered && at.Y < bounds.Y+44 && at.X >= bounds.Right()-108
		box.Body(func() {
			appearance := w.appearance(pane)
			header := workspaceCard(c.Theme)
			if appearance.waiting {
				header = theme.Lerp(header, appearance.color(c.Theme), .07)
			}
			if production && !multi && w.renamePaneID != pane.ID {
				ui.Row(c, func() {
					ui.Text(c, i18n.Text("sidebar.production")).Size(11).Weight(text.Semibold).Color(c.Theme.Error.Text).
						Layout(layout.PadVH(2, 7))
				}, layout.H(24), layout.PadVH(0, 10), layout.Middle(), layout.End()).Bg(header)
			}
			if multi || pane.ChatOpen || w.renamePaneID == pane.ID {
				ui.Row(c, func() {
					appearance.marker(c)
					titleColor := c.Theme.TextSecondary
					if w.view.pane == pane.ID {
						titleColor = c.Theme.Text
					}
					if w.renamePaneID == pane.ID {
						w.paneTitleField(c, pane.ID)
					} else if captionButton(c, title, i18n.Text("sidebar.focusNamedPane", "name", title), nil, text.Regular, titleColor) {
						w.setPane(pane.ID)
					}
					if appearance.visiblePaneBadge() {
						appearance.badge(c)
					}
					ui.Row(c, func() {}, layout.Grow(1))
					if production {
						ui.Text(c, i18n.Text("sidebar.production")).Size(11).Weight(text.Semibold).Color(c.Theme.Error.Text)
					}
					if pane.ChatOpen || multi && terminalChatEligible(tab, &pane) && w.canHandoffChat() {
						surface, blocked, hint, toggle := w.paneSurfaceSwitch(session, tab, &pane)
						agentSurfaceSwitch(c, surface, blocked, hint, true, toggle)
					}
					if headerHovered {
						w.terminalPaneTools(c, pane.ID, multiple, layout.Gap(1), layout.Middle())
					}
				}, layout.H(26), layout.Gap(5), layout.PadVH(0, 9), layout.Middle()).Bg(header)
			}
			if pane.ChatOpen && tab != nil && w.state.Conversations[pane.ConversationID].ID != "" {
				w.paneChat(c, tab.ID, pane, bounds.W < 400)
				return
			}
			if tab := session.TabForPane(pane.ID); tab != nil && tab.Kind == model.SSHTab && pane.Status == model.Running {
				w.paintSSHStatus(c, pane.ID)
			}
			if w.showLegacyPaletteNotice(pane) {
				ui.Row(c, func() {
					ui.Text(c, i18n.Text("sidebar.legacyTerminalPalette")).
						Size(12).Color(c.Theme.Warning.Text).Layout(layout.Grow(1), layout.MinW(0))
				}, layout.PadVH(4, 10), layout.MinW(0)).Bg(c.Theme.Warning.Bg)
			}
			destination, moved := w.paneChatDestination(pane)
			if moved {
				w.terminalChatBanner(c, destination)
			}
			if moved && pane.Status != model.Running {
				ui.Column(c, func() {
					ui.Text(c, i18n.Text("sidebar.conversationAvailableInChat")).Secondary()
				}, layout.Fill(), layout.Center(), layout.Middle(), layout.Pad(15))
			} else if term := w.terms[pane.ID]; term != nil && pane.Status != model.Interrupted {
				ui.Column(c, func() {
					w.renderTerminal(c, pane.ID, term)
				}, layout.Fill(), layout.Pad(15), layout.MinH(0), layout.MinW(0)).
					Bg(w.terminalViewScheme(c.Theme.Dark, w.paneSSHHost(pane.ID)).Background)
			} else {
				w.terminalWithoutStream(c, pane)
			}
			if !moved && pane.Status != model.Running {
				if pane.Command.Kind == model.ToolOperation && tab != nil {
					w.toolOperationFooter(c, session, tab, pane, bounds.W)
				} else {
					w.terminalRestartBar(c, pane)
				}
			}
			if cornerHovered && !multi && w.renamePaneID != pane.ID {
				w.terminalPaneTools(c, pane.ID, multiple, layout.Abs(layout.Unset, 4, 6, layout.Unset), layout.Gap(1), layout.Middle())
			}
			if aiActive {
				ui.Text(c, i18n.Text("aiControl.inUse", "source", aiClientName(activity.Source))).
					Color(aiActivityColor(c.Theme.Dark)).Size(11).
					Layout(layout.Abs(layout.Unset, 6, 8, layout.Unset), layout.PadVH(2, 6))
			}
		})
	})
}

func (w *Window) closePaneDialog(c *ui.Context) {
	action := adaptiveModal(c, &w.closePaneOpen, i18n.Text("sidebar.confirmClosePane"), confirmWidth).OkText(i18n.Text("sidebar.closePane")).CancelText(i18n.Text("sidebar.cancel")).Danger()
	scrollModalBody(c, action, true, func() { ui.Text(c, i18n.Text("sidebar.closePaneDescription")) })
	if action.Ok() {
		w.closePaneOpen = false
		c.Invalidate()
		w.closePaneNow(w.closePaneID)
	}
}

func (w *Window) paneTitleField(c *ui.Context, paneID string) {
	field := ui.Input(c, &w.renamePaneName).A11yLabel(i18n.Text("sidebar.paneTitle")).Size(ui.Small).Layout(layout.Fill(), layout.MinW(40))
	if w.renamePaneFocus {
		field.Focus().SelectAll()
		w.renamePaneFocus = false
	}
	if field.Submitted() {
		w.call(ipc.Control{Op: "renamePane", SessionID: w.view.session, PaneID: paneID, Name: w.renamePaneName}, nil)
		w.renamePaneID = ""
		w.setPane(paneID)
	} else if field.Focused() && c.Escape() {
		w.renamePaneID = ""
		w.setPane(paneID)
	}
}

func terminalPaneBorder(th *theme.Theme, focused bool) theme.Color {
	if th.Dark {
		if focused {
			return theme.RGBA(255, 255, 255, .25)
		}
		return theme.RGBA(255, 255, 255, .08)
	}
	if focused {
		return theme.Hex("#a1a1aa")
	}
	return theme.Hex("#e4e4e7")
}

func (w *Window) restart(id string) {
	w.callWithCodexIdentification(ipc.Control{Op: "restartPane", SessionID: w.view.session, PaneID: id}, func(r ipc.Result) {
		w.removePane(r.PaneID)
		w.syncPanes()
		w.setPane(r.PaneID)
	})
}

func (w *Window) terminalWithoutStream(c *ui.Context, pane model.Pane) {
	ui.Column(c, func() {
		label := w.appearance(pane).label
		if pane.Status == model.Interrupted && !pane.InterruptedAt.IsZero() {
			label += " " + pane.InterruptedAt.Local().Format("01/02 15:04")
		}
		ui.Row(c, func() {
			ui.Text(c, "───  "+label+"  ───").Size(c.Theme.FontSizeSM).Secondary()
		}, layout.Center())
	}, layout.Fill(), layout.Center(), layout.Gap(6), layout.Pad(15))
}

func (w *Window) terminalRestartBar(c *ui.Context, pane model.Pane) {
	ui.Row(c, func() {
		label := w.appearance(pane).label
		if pane.Status == model.Interrupted && !pane.InterruptedAt.IsZero() {
			label += " · " + pane.InterruptedAt.Local().Format("01/02 15:04")
		}
		ui.Text(c, label).Size(12.5).Secondary().Layout(layout.Grow(1), layout.MinW(0))
		if ui.Button(c, i18n.Text("sidebar.restartInSameDirectory")).Small().Disabled(w.client == nil || w.busy).Clicked() {
			w.restart(pane.ID)
		}
	}, layout.Middle(), layout.Gap(8), layout.PadVH(8, 12)).
		Bg(c.Theme.ItemHoverBg).Border(1, c.Theme.BorderSecondary).Radius(8)
}

func toolButton(c *ui.Context, glyph *icon.Icon, label string, disabled bool, action func()) {
	ui.Tooltip(c, label, func() {
		ui.Disabled(c, disabled, func() {
			if ui.IconButton(c, glyph, label).Size(28, 16).Clicked() {
				action()
			}
		})
	})
}

func backgroundServiceAppearance(connection string) statusAppearance {
	switch connection {
	case connectionRunning:
		return statusAppearance{label: i18n.Text("sidebar.running"), tag: "success"}
	case connectionConnecting:
		return statusAppearance{label: i18n.Text("sidebar.connecting"), tag: "processing"}
	case connectionReconnecting:
		return statusAppearance{label: i18n.Text("sidebar.reconnecting"), tag: "processing"}
	case connectionFailed:
		return statusAppearance{label: i18n.Text("sidebar.connectionFailed"), tag: "error"}
	case connectionStartupFailed:
		return statusAppearance{label: i18n.Text("sidebar.startupFailed"), tag: "error"}
	case connectionIncompatible:
		return statusAppearance{label: i18n.Text("sidebar.incompatibleVersion"), tag: "error"}
	default:
		return statusAppearance{label: connection}
	}
}

func backgroundServiceLabel(status statusAppearance) string {
	return i18n.Text("sidebar.backgroundService", "status", status.label)
}

func (w *Window) serviceIndicator(c *ui.Context) {
	status := backgroundServiceAppearance(w.connection)
	label := backgroundServiceLabel(status)
	ui.Tooltip(c, label, func() {
		ui.Row(c, func() {
			ui.Row(c, func() {}, layout.Size(8, 8)).A11yHidden().Radius(4).Bg(status.color(c.Theme))
		}, layout.Size(22, 22), layout.Center()).
			Semantics(a11y.RoleText, label)
	})
}
