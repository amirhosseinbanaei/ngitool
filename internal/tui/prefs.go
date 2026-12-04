package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// Prefs is the per-user dashboard file, $XDG_CONFIG_HOME/ngitool/tui.json
// (else ~/.config/ngitool/tui.json). It is per user, never in /etc/ngitool:
// root and the unprivileged users of a shared server each keep their own.
// Keys this version does not know are kept when it rewrites the file.
type Prefs struct {
	Theme string
	raw   map[string]json.RawMessage
}

// PrefsPath is the file's location for this environment.
func PrefsPath(getenv func(string) string, home string) (string, error) {
	if d := getenv("XDG_CONFIG_HOME"); d != "" && filepath.IsAbs(d) {
		return filepath.Join(d, "ngitool", "tui.json"), nil
	}
	if home == "" {
		return "", errors.New("no home directory and no XDG_CONFIG_HOME")
	}
	return filepath.Join(home, ".config", "ngitool", "tui.json"), nil
}

// LoadPrefs reads the file. A missing file is empty and no error.
func LoadPrefs(path string) (Prefs, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Prefs{}, nil
	}
	if err != nil {
		return Prefs{}, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return Prefs{}, fmt.Errorf("%s: %w", path, err)
	}
	p := Prefs{raw: raw}
	if v, ok := raw["theme"]; ok {
		if err := json.Unmarshal(v, &p.Theme); err != nil {
			return Prefs{raw: raw}, fmt.Errorf("%s: theme: %w", path, err)
		}
	}
	return p, nil
}

// SavePrefs writes the file atomically (0600 in a 0700 directory).
func SavePrefs(path string, p Prefs) error {
	raw := make(map[string]json.RawMessage, len(p.raw)+1)
	for k, v := range p.raw {
		raw[k] = v
	}
	if p.Theme != "" {
		v, _ := json.Marshal(p.Theme)
		raw["theme"] = v
	}
	b, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tui-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op after the rename
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// SaveTheme sets the theme in the file, keeping every other key.
func SaveTheme(path, theme string) error {
	p, err := LoadPrefs(path)
	if err != nil {
		return err
	}
	p.Theme = theme
	return SavePrefs(path, p)
}

// ResolveTheme picks the theme: the --theme flag, then NGITOOL_THEME, then
// the file, then the default. A bad value gives a warning for the footer and
// falls through to the next.
func ResolveTheme(flag, env string, p Prefs, loadErr error) (theme, warning string) {
	var warns []string
	for _, c := range []struct{ name, from string }{{flag, "--theme"}, {env, "NGITOOL_THEME"}, {p.Theme, "tui.json"}} {
		if c.name == "" {
			continue
		}
		if ui.ValidTheme(c.name) {
			theme = c.name
			break
		}
		warns = append(warns, fmt.Sprintf("unknown theme %q from %s", c.name, c.from))
	}
	if loadErr != nil {
		warns = append(warns, "tui.json: "+loadErr.Error())
	}
	if theme == "" {
		theme = ui.DefaultTheme
	}
	return theme, strings.Join(warns, "; ")
}
