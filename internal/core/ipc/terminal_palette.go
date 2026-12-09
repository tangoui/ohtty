package ipc

// TerminalPalette uses packed 24-bit RGB values for the terminal's base colors.
type TerminalPalette struct {
	Foreground, Background, Cursor uint32
	ANSI                           [16]uint32
}

func (p TerminalPalette) Valid() bool {
	if p.Foreground > 0xffffff || p.Background > 0xffffff || p.Cursor > 0xffffff {
		return false
	}
	for _, rgb := range p.ANSI {
		if rgb > 0xffffff {
			return false
		}
	}
	return true
}
