package tui

// The empty-state logo: one front door fanning traffic out to three
// upstreams — what NgiTool does — at most 5 lines and 24 columns, drawn in
// the Accent → AccentSoft gradient. Box-drawing for Unicode terminals, plain
// ASCII otherwise.

func logoUnicode() []string {
	return []string{
		"        ╭─────╮",
		"  ━━━━━━┥ ngt ┝━━┳━━ ●",
		"        ╰─────╯  ┣━━ ●",
		"                 ┗━━ ●",
	}
}

func logoASCII() []string {
	return []string{
		"        +-----+",
		"  ------| ngt |--+-- o",
		"        +-----+  +-- o",
		"                 `-- o",
	}
}

func logoArt(ascii bool) []string {
	if ascii {
		return logoASCII()
	}
	return logoUnicode()
}

// brandText is the wordmark at the left of the header.
func brandText(ascii bool) string {
	if ascii {
		return "<> NgiTool"
	}
	return "◇ NgiTool"
}
