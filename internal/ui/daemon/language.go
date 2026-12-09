package daemon

import "github.com/tangoui/ohtty/internal/core/i18n"

// language reads the current preference for callers that do not hold d.mu.
func (d *Daemon) language() i18n.Language {
	d.mu.Lock()
	language := d.state.Settings.Language
	d.mu.Unlock()
	return i18n.Resolve(language)
}
