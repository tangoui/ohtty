package window

var builtinTerminalSchemes = []terminalScheme{
	{
		ID: "ohtty-light", nameKey: "scheme.preset.ohtty-light", Dark: false,
		Background: "#fafafa", Foreground: "#27272a", Cursor: "#27272a", Selection: "#d4d4d8",
		Palette: [16]string{"#27272a", "#c2410c", "#15803d", "#a16207", "#1d4ed8", "#a21caf", "#0e7490", "#d4d4d8", "#71717a", "#ea580c", "#16a34a", "#ca8a04", "#2563eb", "#c026d3", "#0891b2", "#f4f4f5"},
	},
	{
		ID: "ohtty-dark", nameKey: "scheme.preset.ohtty-dark", Dark: true,
		Background: "#1e1f22", Foreground: "#d4d4d8", Cursor: "#e4e4e7", Selection: "#3f3f46",
		Palette: [16]string{"#27272a", "#f87171", "#4ade80", "#facc15", "#60a5fa", "#e879f9", "#22d3ee", "#d4d4d8", "#52525b", "#fca5a5", "#86efac", "#fde047", "#93c5fd", "#f0abfc", "#67e8f9", "#fafafa"},
	},
	{
		ID: "solarized-light", nameKey: "scheme.preset.solarized-light", Dark: false,
		Background: "#fdf6e3", Foreground: "#657b83", Cursor: "#586e75", Selection: "#eee8d5",
		Palette: [16]string{"#073642", "#dc322f", "#859900", "#b58900", "#268bd2", "#d33682", "#2aa198", "#eee8d5", "#002b36", "#cb4b16", "#586e75", "#657b83", "#839496", "#6c71c4", "#93a1a1", "#fdf6e3"},
	},
	{
		ID: "solarized-dark", nameKey: "scheme.preset.solarized-dark", Dark: true,
		Background: "#002b36", Foreground: "#839496", Cursor: "#93a1a1", Selection: "#073642",
		Palette: [16]string{"#073642", "#dc322f", "#859900", "#b58900", "#268bd2", "#d33682", "#2aa198", "#eee8d5", "#002b36", "#cb4b16", "#586e75", "#657b83", "#839496", "#6c71c4", "#93a1a1", "#fdf6e3"},
	},
	{
		ID: "github-light", nameKey: "scheme.preset.github-light", Dark: false,
		Background: "#ffffff", Foreground: "#24292f", Cursor: "#0969da", Selection: "#ddf4ff",
		Palette: [16]string{"#24292f", "#cf222e", "#116329", "#4d2d00", "#0969da", "#8250df", "#1b7c83", "#6e7781", "#57606a", "#a40e26", "#1a7f37", "#633c01", "#218bff", "#a475f9", "#3192aa", "#8c959f"},
	},
	{
		ID: "one-dark", Name: "One Dark", Dark: true,
		Background: "#282c34", Foreground: "#abb2bf", Cursor: "#528bff", Selection: "#3e4451",
		Palette: [16]string{"#282c34", "#e06c75", "#98c379", "#e5c07b", "#61afef", "#c678dd", "#56b6c2", "#abb2bf", "#5c6370", "#e06c75", "#98c379", "#e5c07b", "#61afef", "#c678dd", "#56b6c2", "#ffffff"},
	},
	{
		ID: "dracula", Name: "Dracula", Dark: true,
		Background: "#282a36", Foreground: "#f8f8f2", Cursor: "#f8f8f2", Selection: "#44475a",
		Palette: [16]string{"#21222c", "#ff5555", "#50fa7b", "#f1fa8c", "#bd93f9", "#ff79c6", "#8be9fd", "#f8f8f2", "#6272a4", "#ff6e6e", "#69ff94", "#ffffa5", "#d6acff", "#ff92df", "#a4ffff", "#ffffff"},
	},
	{
		ID: "nord", Name: "Nord", Dark: true,
		Background: "#2e3440", Foreground: "#d8dee9", Cursor: "#d8dee9", Selection: "#434c5e",
		Palette: [16]string{"#3b4252", "#bf616a", "#a3be8c", "#ebcb8b", "#81a1c1", "#b48ead", "#88c0d0", "#e5e9f0", "#4c566a", "#bf616a", "#a3be8c", "#ebcb8b", "#81a1c1", "#b48ead", "#8fbcbb", "#eceff4"},
	},
	{
		ID: "tokyo-night", Name: "Tokyo Night", Dark: true,
		Background: "#1a1b26", Foreground: "#c0caf5", Cursor: "#c0caf5", Selection: "#33467c",
		Palette: [16]string{"#15161e", "#f7768e", "#9ece6a", "#e0af68", "#7aa2f7", "#bb9af7", "#7dcfff", "#a9b1d6", "#414868", "#f7768e", "#9ece6a", "#e0af68", "#7aa2f7", "#bb9af7", "#7dcfff", "#c0caf5"},
	},
	{
		ID: "catppuccin-latte", Name: "Catppuccin Latte", Dark: false,
		Background: "#eff1f5", Foreground: "#4c4f69", Cursor: "#dc8a78", Selection: "#ccd0da",
		Palette: [16]string{"#5c5f77", "#d20f39", "#40a02b", "#df8e1d", "#1e66f5", "#ea76cb", "#179299", "#acb0be", "#6c6f85", "#d20f39", "#40a02b", "#df8e1d", "#1e66f5", "#ea76cb", "#179299", "#bcc0cc"},
	},
	{
		ID: "catppuccin-mocha", Name: "Catppuccin Mocha", Dark: true,
		Background: "#1e1e2e", Foreground: "#cdd6f4", Cursor: "#f5e0dc", Selection: "#45475a",
		Palette: [16]string{"#45475a", "#f38ba8", "#a6e3a1", "#f9e2af", "#89b4fa", "#f5c2e7", "#94e2d5", "#bac2de", "#585b70", "#f38ba8", "#a6e3a1", "#f9e2af", "#89b4fa", "#f5c2e7", "#94e2d5", "#a6adc8"},
	},
	{
		ID: "gruvbox-dark", nameKey: "scheme.preset.gruvbox-dark", Dark: true,
		Background: "#282828", Foreground: "#ebdbb2", Cursor: "#ebdbb2", Selection: "#504945",
		Palette: [16]string{"#282828", "#cc241d", "#98971a", "#d79921", "#458588", "#b16286", "#689d6a", "#a89984", "#928374", "#fb4934", "#b8bb26", "#fabd2f", "#83a598", "#d3869b", "#8ec07c", "#ebdbb2"},
	},
}
