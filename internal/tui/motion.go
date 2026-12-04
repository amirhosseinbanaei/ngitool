package tui

import (
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Motion: a spinner at 100 ms only while a check, doctor or slow load runs,
// a 3 s pulse on a row whose health turns bad, and 4 s toasts. The
// animation tick runs only while something animates.
const (
	frameEvery = 100 * time.Millisecond
	pulseStep  = 300 * time.Millisecond
	pulseFor   = 3 * time.Second
	toastFor   = 4 * time.Second
)

type (
	animMsg  struct{}
	toastMsg struct{ id int }
)

type toastKind int

const (
	toastInfo toastKind = iota
	toastWarn
	toastError
)

type toast struct {
	text string
	kind toastKind
}

func spinnerFrames(ascii bool) []string {
	if ascii {
		return []string{"|", "/", "-", "\\"}
	}
	return []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
}

// animOn reports whether pulses may run: not with reduced motion, and not
// without colour. The spinner runs regardless: it says work is going on.
func (m Model) animOn() bool { return !m.opts.NoMotion && m.theme.Color }

func (m Model) spinnerFrame() string {
	f := spinnerFrames(m.theme.ASCII)
	return f[m.frame%len(f)]
}

// pulseOn reports whether a row that just turned bad is in the bright half
// of its pulse.
func (m Model) pulseOn(key string, now time.Time) bool {
	start, ok := m.pulses[key]
	if !ok || !m.animOn() {
		return false
	}
	d := now.Sub(start)
	return d >= 0 && d < pulseFor && (d/pulseStep)%2 == 0
}

// needAnim reports whether the animation tick should run.
func (m Model) needAnim() bool { return m.busy() || (m.animOn() && len(m.pulses) > 0) }

func animCmd() tea.Cmd {
	return tea.Tick(frameEvery, func(time.Time) tea.Msg { return animMsg{} })
}

// stepAnim advances the spinner and drops finished pulses.
func (m *Model) stepAnim() {
	m.frame++
	now := m.opts.Now()
	for k, start := range m.pulses {
		if now.Sub(start) >= pulseFor {
			delete(m.pulses, k)
		}
	}
}

// showToast replaces any toast and returns the timer that clears it.
func (m *Model) showToast(text string, kind toastKind) tea.Cmd {
	m.toastID++
	m.toast = toast{text, kind}
	id := m.toastID
	return tea.Tick(toastFor, func(time.Time) tea.Msg { return toastMsg{id} })
}

func (m Model) toastText() string {
	st := m.theme.st
	switch m.toast.kind {
	case toastError:
		return st.err.S(m.toast.text)
	case toastWarn:
		return st.warnBold.S(m.toast.text)
	}
	return st.text.S(m.toast.text)
}

// toastBox is the toast as a rounded mini-panel on wide screens; narrow
// screens show it at the right end of the footer.
func (m Model) toastBox(L layout) []string {
	if m.toast.text == "" || !L.wideToast || L.body.h < 3 {
		return nil
	}
	text := m.theme.Truncate(m.toastText(), max(1, L.body.w/2))
	w := ansi.StringWidth(text) + 4
	return m.panel("", "", w, 3, true, []string{" " + text})
}

// noticeChanges pulses routes that went down and apps that left their
// network since the last data, with a toast. Nothing on the first data.
func (m *Model) noticeChanges(first bool) tea.Cmd {
	now := map[string]string{}
	for _, r := range m.data.Routes {
		now["route:"+r.ID] = r.Health.State
	}
	if !m.data.DockerAt.IsZero() { // app states mean nothing before docker answered
		for _, a := range m.data.Apps {
			now["app:"+a.Name] = a.Status
		}
	}
	prev := m.prevHealth
	m.prevHealth = now
	if first || prev == nil {
		return nil
	}
	var cmd tea.Cmd
	bad := func(s string) bool {
		return s == HealthDown || s == "detached" || s == "lines missing" || s == "missing"
	}
	keys := make([]string, 0, len(now))
	for k := range now {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s := now[k]
		if p, had := prev[k]; !had || !bad(s) || bad(p) {
			continue
		}
		if m.animOn() {
			m.pulses[k] = m.opts.Now()
		}
		name, what := strings.TrimPrefix(k, "route:"), " is down"
		if app, ok := strings.CutPrefix(k, "app:"); ok {
			name, what = app, " is "+s
		}
		cmd = m.showToast(m.theme.sym("✖ ", "x ")+name+what, toastError)
	}
	return cmd
}
