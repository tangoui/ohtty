package hookconfig

// Helpers that only tests call; the app uses the variants they wrap.

func (c Config) Preview(undo bool) ([]Change, error) {
	return c.previewPrimary("", undo, read)
}
