package window

import (
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

const panelMargin = 16

type panelWidth struct {
	ratio, minimum, maximum float32
}

var (
	chooserWidth      = panelWidth{0.58, 520, 960}
	confirmWidth      = panelWidth{0.38, 350, 560}
	detailWidth       = panelWidth{0.60, 520, 1040}
	modelWidth        = panelWidth{0.38, 376, 640}
	permissionWidth   = panelWidth{0.32, 320, 400}
	notificationWidth = panelWidth{0.30, 348, 400}
	drawerWidth       = panelWidth{0.42, 420, 780}
	settingsWidth     = panelWidth{0.68, 680, 1120}
)

func (p panelWidth) fit(viewport float32) float32 {
	return max(1, min(max(p.minimum, viewport*p.ratio), p.maximum, viewport-2*panelMargin))
}

func panelBodyHeight(viewport, chrome float32) float32 {
	return max(1, min(0.74*viewport, viewport-2*panelMargin)-chrome)
}

func adaptiveModal(c *ui.Context, open *bool, title string, width panelWidth) *ui.ModalW {
	return ui.Modal(c, open, title).Width(width.fit(c.Size().W)).MaskClosable(true).Keyboard(true)
}

func adaptiveDrawer(c *ui.Context, open *bool, title string) *ui.DrawerW {
	return ui.Drawer(c, open, title).Size(drawerWidth.fit(c.Size().W)).MaskClosable(true).Keyboard(true)
}

func modalChrome(c *ui.Context, footer bool) float32 {
	th := c.ThemeFor(theme.CompModal)
	tk := th.Components.Modal
	titleHeight := tk.TitleLineHeight
	if titleHeight <= 0 {
		titleHeight = tk.TitleFontSize * float32(th.LineHeight)
	}
	chrome := 2*tk.PaddingBlock + titleHeight + tk.HeaderMarginBottom
	if footer {
		chrome += tk.FooterMarginTop + th.ControlHeight
	}
	return chrome
}

func scrollModalBody(c *ui.Context, dialog *ui.ModalW, footer bool, body func()) {
	dialog.Body(func() {
		ui.Scroll(c, body, layout.MaxH(panelBodyHeight(c.Size().H, modalChrome(c, footer))))
	})
}
