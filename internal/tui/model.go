package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// Options configure the dashboard.
type Options struct {
	Source   Source
	Interval time.Duration // state.json re-read; default 2 s
	Theme    Theme
	Now      func() time.Time
	// Command builds `ngitool <args>`: the binary itself (paths.Executable),
	// so every action is the CLI's own command.
	Command func(args ...string) *exec.Cmd
	// Run launches an action; nil hands the terminal to Command's process
	// (tea.Exec) and pauses after it. Tests record the arguments instead.
	Run func(args []string) tea.Cmd
	// SaveTheme keeps a theme chosen with t or /theme; nil saves nothing.
	SaveTheme func(name string) error
	// ReadOnly: not root. Actions are disabled with ReadOnlyWhy.
	ReadOnly    bool
	ReadOnlyWhy string
	Warning     string // shown in the footer at start (a bad tui.json, say)
	NoMotion    bool   // no pulses (NGITOOL_REDUCED_MOTION=1, or no colour)
	Version     string
}

// Refresh cadences.
const (
	dockerEvery = 5 * time.Second
	scanEvery   = 60 * time.Second // the scan cache's own age limit
	dnsEvery    = 10 * time.Minute
)

type mode int

const (
	modeList mode = iota
	modeDetail
	modeHelp
	modeConfirm
	modeRebuild
)

// load kinds run independently, so a slow scan never holds up state.
type loadKind int

const (
	loadState loadKind = iota
	loadDocker
	loadScan
	loadDNS
	loadKinds
)

// confirmation is the destructive-action modal: it defaults to No.
type confirmation struct {
	title string
	body  []string
	args  []string
	yes   bool
}

// Model is the Bubble Tea model.
type Model struct {
	opts  Options
	theme Theme

	data    *Data
	loadErr string
	loading [loadKinds]bool
	lastAt  [loadKinds]time.Time

	section section
	cursor  [sectionCount]int
	offset  [sectionCount]int
	filter  [sectionCount]string
	rows    []item // the current section's rows, filtered

	width, height int
	mode          mode
	focusDetail   bool
	detailOff     int

	bar            textinput.Model
	barOn          bool
	barErr         string
	barSel, barOff int

	confirm  confirmation
	rebuild  string // the app the rebuild modal is for
	rebuildN bool   // the modal's choice: --no-cache
	helpOff  int

	checks     []Check
	checksAt   time.Time
	checking   bool // a live route check runs
	doctoring  bool // doctor runs
	checkStart time.Time

	status    string
	statusErr bool

	frame       int
	animPending bool
	pulses      map[string]time.Time
	toast       toast
	toastID     int
	prevHealth  map[string]string

	lay      layout
	listRows int
}

// New returns the model; run it with tea.NewProgram(m).
func New(o Options) Model {
	if o.Interval <= 0 {
		o.Interval = 2 * time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Theme.Name == "" {
		o.Theme.Name = ui.DefaultTheme
	}
	m := Model{opts: o, theme: o.Theme.Compile(), width: 80, height: 24, pulses: map[string]time.Time{}}
	m.bar = m.newBar()
	if o.Warning != "" {
		m.status, m.statusErr = o.Warning, true
	}
	return m
}

// Messages.
type (
	dataMsg struct {
		kind loadKind
		data *Data
		err  error
	}
	tickMsg      struct{}
	checkDoneMsg struct {
		rows []RouteCheck
		err  error
	}
	doctorDoneMsg struct {
		checks []Check
		err    error
	}
	execDoneMsg struct {
		args []string
		err  error
	}
	themeSavedMsg struct {
		name string
		err  error
	}
)

// Init loads state at once, then the slower parts, starts the timer and
// asks for the terminal's background.
func (m Model) Init() tea.Cmd {
	m.loading[loadState] = true
	return tea.Batch(m.loadCmd(loadState, Refresh{}), m.tickCmd(), tea.RequestBackgroundColor,
		func() tea.Msg { return tickMsg{} })
}

func (m Model) loadCmd(kind loadKind, want Refresh) tea.Cmd {
	src := m.opts.Source
	if src == nil {
		return nil
	}
	return func() tea.Msg {
		timeout := 15 * time.Second
		if want.Scan || want.DNS {
			timeout = 90 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		d, err := src.Load(ctx, want)
		return dataMsg{kind, d, err}
	}
}

func (m Model) tickCmd() tea.Cmd {
	return tea.Tick(m.opts.Interval, func(time.Time) tea.Msg { return tickMsg{} })
}

// startLoad starts a load of kind unless one is already running.
func (m *Model) startLoad(kind loadKind, want Refresh) tea.Cmd {
	if m.loading[kind] {
		return nil
	}
	m.loading[kind] = true
	m.lastAt[kind] = m.opts.Now()
	return m.loadCmd(kind, want)
}

// due starts every load whose cadence has come round.
func (m *Model) due() tea.Cmd {
	now := m.opts.Now()
	cmds := []tea.Cmd{m.startLoad(loadState, Refresh{})}
	if now.Sub(m.lastAt[loadDocker]) >= dockerEvery {
		cmds = append(cmds, m.startLoad(loadDocker, Refresh{Docker: true}))
	}
	if now.Sub(m.lastAt[loadScan]) >= scanEvery {
		cmds = append(cmds, m.startLoad(loadScan, Refresh{Scan: true}))
	}
	if now.Sub(m.lastAt[loadDNS]) >= dnsEvery {
		cmds = append(cmds, m.startLoad(loadDNS, Refresh{DNS: true}))
	}
	return tea.Batch(cmds...)
}

// refreshAll is R: everything now, the scan fresh.
func (m *Model) refreshAll() tea.Cmd {
	return tea.Batch(m.startLoad(loadState, Refresh{}), m.startLoad(loadDocker, Refresh{Docker: true}),
		m.startLoad(loadScan, Refresh{Scan: true, Fresh: true}))
}

// busy reports background work the header shows a spinner for.
func (m Model) busy() bool { return m.checking || m.doctoring }

// Update handles one message; every slow thing runs in a tea.Cmd.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	nm := next.(Model)
	nm.syncLayout()
	if nm.needAnim() && !nm.animPending {
		nm.animPending = true
		cmd = tea.Batch(cmd, animCmd())
	}
	return nm, cmd
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.bar.SetWidth(max(8, m.width-8))
		m.clamp()
		return m, nil
	case tea.BackgroundColorMsg:
		dark := msg.IsDark()
		m.theme.Dark = &dark
		m.theme = m.theme.Compile()
		return m, nil
	case tickMsg:
		return m, tea.Batch(m.tickCmd(), m.due())
	case animMsg:
		m.animPending = false
		m.stepAnim()
		return m, nil
	case toastMsg:
		if msg.id == m.toastID {
			m.toast = toast{}
		}
		return m, nil
	case themeSavedMsg:
		if msg.err != nil {
			return m, m.showToast("theme "+msg.name+" not saved: "+firstLine(msg.err.Error()), toastError)
		}
		return m, nil
	case dataMsg:
		m.loading[msg.kind] = false
		if msg.err != nil {
			m.loadErr = firstLine(msg.err.Error())
			return m, nil
		}
		m.loadErr = ""
		return m, m.setData(msg.data)
	case checkDoneMsg:
		m.checking = false
		if msg.err != nil {
			return m, tea.Batch(m.showToast("route check: "+firstLine(msg.err.Error()), toastError), m.startLoad(loadState, Refresh{}))
		}
		up, down, skipped := 0, 0, 0
		for _, r := range msg.rows {
			switch {
			case r.Skip != "":
				skipped++
			case r.OK:
				up++
			default:
				down++
			}
		}
		text := fmt.Sprintf("checked %s: %d up", plural(len(msg.rows), "route"), up)
		kind := toastInfo
		if down > 0 {
			text += fmt.Sprintf(", %d down", down)
			kind = toastError
		}
		if skipped > 0 {
			text += fmt.Sprintf(", %d skipped", skipped)
		}
		m.loading[loadState] = false
		return m, tea.Batch(m.showToast(text, kind), m.startLoad(loadState, Refresh{}))
	case doctorDoneMsg:
		m.doctoring = false
		if msg.err != nil {
			return m, m.showToast("doctor: "+firstLine(msg.err.Error()), toastError)
		}
		m.checks, m.checksAt = msg.checks, m.opts.Now()
		m.buildRows()
		ok, warn, fail := checkCounts(m.checks)
		kind := toastInfo
		if fail > 0 {
			kind = toastError
		}
		return m, m.showToast(fmt.Sprintf("doctor: %d ok, %d warnings, %d failed", ok, warn, fail), kind)
	case execDoneMsg:
		text, kind := "✔ ngitool "+strings.Join(msg.args, " "), toastInfo
		if m.theme.ASCII {
			text = "ok: ngitool " + strings.Join(msg.args, " ")
		}
		if msg.err != nil {
			text, kind = "ngitool "+strings.Join(msg.args, " ")+": "+exitText(msg.err), toastError
		}
		return m, tea.Batch(m.showToast(text, kind), m.refreshAll())
	case tea.PasteMsg:
		if m.barOn {
			var cmd tea.Cmd
			m.bar, cmd = m.bar.Update(msg)
			m.barChanged()
			return m, cmd
		}
		return m, nil
	case tea.MouseWheelMsg:
		return m.mouseWheel(msg)
	case tea.MouseClickMsg:
		return m.mouseClick(msg)
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	if m.barOn {
		var cmd tea.Cmd
		m.bar, cmd = m.bar.Update(msg)
		return m, cmd
	}
	return m, nil
}

// exitText is how a finished command ended: cancelled, interrupted, exit N.
func exitText(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		switch ee.ExitCode() {
		case 1:
			return "failed or cancelled (exit 1)"
		case 2:
			return "usage error (exit 2)"
		case 130:
			return "interrupted"
		}
		return fmt.Sprintf("exit %d", ee.ExitCode())
	}
	return firstLine(err.Error())
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// setData replaces the data, keeps every section's selection on the same
// row, and pulses rows whose health turned bad.
func (m *Model) setData(d *Data) tea.Cmd {
	if d == nil {
		return nil
	}
	first := m.data == nil
	keep := m.selectedKey()
	m.data = d
	cmd := m.noticeChanges(first)
	m.buildRows()
	m.selectKey(keep)
	return cmd
}

// ── rows ─────────────────────────────────────────────────────────────────────

// buildRows rebuilds the current section's rows with its filter.
func (m *Model) buildRows() {
	all := m.sectionRows(m.section)
	f := strings.ToLower(strings.TrimSpace(m.filter[m.section]))
	m.rows = m.rows[:0]
	for _, it := range all {
		if f == "" || strings.Contains(strings.ToLower(it.search), f) {
			m.rows = append(m.rows, it)
		}
	}
	m.clamp()
}

func (m *Model) clamp() {
	c := &m.cursor[m.section]
	if *c >= len(m.rows) {
		*c = len(m.rows) - 1
	}
	if *c < 0 {
		*c = 0
	}
}

// selected is the current row, or nil.
func (m Model) selected() *item {
	c := m.cursor[m.section]
	if c < 0 || c >= len(m.rows) {
		return nil
	}
	return &m.rows[c]
}

func (m Model) selectedKey() string {
	if it := m.selected(); it != nil {
		return it.key
	}
	return ""
}

func (m *Model) selectKey(key string) {
	if key == "" {
		return
	}
	for i, it := range m.rows {
		if it.key == key {
			m.cursor[m.section] = i
			return
		}
	}
}

func (m *Model) move(d int) {
	m.cursor[m.section] += d
	m.clamp()
	m.detailOff = 0
}

// setSection switches section; the selection and filter of each are kept.
func (m *Model) setSection(s section) {
	if s < 0 || s >= sectionCount {
		return
	}
	m.section = s
	m.mode, m.focusDetail, m.detailOff = modeList, false, 0
	m.buildRows()
}

func (m Model) narrow() bool { return m.width < narrowWidth }

// ── keys ─────────────────────────────────────────────────────────────────────

// shortcuts are the keys that act; any other printable key starts a filter.
const shortcuts = "jkGaexubrlcdtyRq?12345678"

func (m Model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if k == "ctrl+c" {
		return m, tea.Quit
	}
	if m.barOn {
		return m.barKey(msg)
	}
	switch m.mode {
	case modeHelp:
		switch k {
		case "j", "down":
			m.helpOff++
		case "k", "up":
			m.helpOff = max(0, m.helpOff-1)
		case "pgdown":
			m.helpOff += m.height / 2
		case "pgup":
			m.helpOff = max(0, m.helpOff-m.height/2)
		default:
			m.mode = modeList
		}
		return m, nil
	case modeConfirm:
		switch k {
		case "y", "Y":
			return m.confirmed()
		case "left", "right", "tab", "shift+tab", "h", "l":
			m.confirm.yes = !m.confirm.yes
		case "enter":
			if m.confirm.yes {
				return m.confirmed()
			}
			m.mode = modeList
		case "n", "N", "esc", "q":
			m.mode = modeList
		}
		return m, nil
	case modeRebuild:
		switch k {
		case "left", "right", "tab", "shift+tab", "h", "l":
			m.rebuildN = !m.rebuildN
		case "y", "Y":
			m.rebuildN = true
			return m.rebuildNow()
		case "n", "N":
			m.rebuildN = false
			return m.rebuildNow()
		case "enter":
			return m.rebuildNow()
		case "esc", "q":
			m.mode = modeList
		}
		return m, nil
	case modeDetail:
		switch k {
		case "esc", "q", "backspace":
			m.mode = modeList
			return m, nil
		case "up", "k":
			m.detailOff = max(0, m.detailOff-1)
			return m, nil
		case "down", "j":
			m.detailOff++
			return m, nil
		case "pgup":
			m.detailOff = max(0, m.detailOff-m.height/2)
			return m, nil
		case "pgdown":
			m.detailOff += m.height / 2
			return m, nil
		}
	}

	switch k {
	case "q":
		return m, tea.Quit
	case "esc":
		switch {
		case m.filter[m.section] != "":
			m.filter[m.section] = ""
			m.buildRows()
		case m.focusDetail:
			m.focusDetail = false
		}
		return m, nil
	case "tab", "shift+tab":
		if m.mode == modeList && m.lay.detail.w > 0 && m.lay.list.w > 0 {
			m.focusDetail = !m.focusDetail
			return m, nil
		}
		if k == "tab" {
			m.setSection((m.section + 1) % sectionCount)
		} else {
			m.setSection((m.section + sectionCount - 1) % sectionCount)
		}
		return m, nil
	case "right", "left":
		if k == "right" {
			m.setSection((m.section + 1) % sectionCount)
		} else {
			m.setSection((m.section + sectionCount - 1) % sectionCount)
		}
		return m, nil
	case "1", "2", "3", "4", "5", "6", "7", "8":
		m.setSection(section(k[0] - '1'))
		return m, nil
	case "up", "k", "down", "j", "pgup", "pgdown":
		if m.focusDetail && m.lay.detail.w > 0 {
			switch k {
			case "up", "k":
				m.detailOff = max(0, m.detailOff-1)
			case "down", "j":
				m.detailOff++
			case "pgup":
				m.detailOff = max(0, m.detailOff-max(1, m.lay.detail.h-3))
			case "pgdown":
				m.detailOff += max(1, m.lay.detail.h-3)
			}
			return m, nil
		}
		switch k {
		case "up", "k":
			m.move(-1)
		case "down", "j":
			m.move(1)
		case "pgup":
			m.move(-max(1, m.listRows-1))
		case "pgdown":
			m.move(max(1, m.listRows-1))
		}
		return m, nil
	case "home":
		m.move(-len(m.rows))
		return m, nil
	case "end", "G":
		m.move(len(m.rows))
		return m, nil
	case "enter":
		return m.open()
	case "/", ":":
		return m.openBar("/")
	case "?":
		m.mode, m.helpOff = modeHelp, 0
		return m, nil
	case "t":
		return m, m.setTheme(m.nextTheme())
	case "R":
		return m, tea.Batch(m.refreshAll(), m.showToast("refreshing", toastInfo))
	case "c":
		return m.checkRoutes()
	case "d":
		return m.runDoctor()
	case "y":
		return m.copySelected()
	case "a", "e", "x", "u", "b", "l", "r":
		return m.action(k)
	}
	// Any other printable key starts typing a filter.
	if msg.Text != "" && msg.Text != " " && !strings.ContainsAny(msg.Text, shortcuts) &&
		msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0 {
		return m.openBar(msg.Text)
	}
	return m, nil
}

// open is Enter: on Overview it goes to the problem's row; on a narrow
// screen it opens the detail full-screen; else it focuses the detail.
func (m Model) open() (tea.Model, tea.Cmd) {
	sel := m.selected()
	if sel == nil {
		return m, nil
	}
	if it := *sel; m.section == secOverview && it.jump != "" { // a copy: setSection reuses rows
		m.setSection(it.jumpTo)
		m.selectKey(it.jump)
		return m, nil
	}
	if m.lay.detail.w == 0 || m.narrow() {
		m.mode, m.detailOff = modeDetail, 0
		return m, nil
	}
	m.focusDetail = true
	return m, nil
}

// nextTheme is the theme after the current one.
func (m Model) nextTheme() string {
	names := ui.Themes()
	for i, n := range names {
		if n == m.theme.Name {
			return names[(i+1)%len(names)]
		}
	}
	return names[0]
}

// setTheme applies a theme at once, shows a toast and saves it in the
// background; a failed save keeps the theme for this run.
func (m *Model) setTheme(name string) tea.Cmd {
	m.theme.Name = name
	m.theme = m.theme.Compile()
	cmd := m.showToast("theme: "+name, toastInfo)
	if save := m.opts.SaveTheme; save != nil {
		cmd = tea.Batch(cmd, func() tea.Msg { return themeSavedMsg{name, save(name)} })
	}
	return cmd
}

// checkRoutes is c: a live check in the background, rows update on return.
func (m Model) checkRoutes() (tea.Model, tea.Cmd) {
	if why := m.readOnly("checking routes writes the health cache"); why != "" {
		return m, m.showToast(why, toastError)
	}
	if m.checking {
		return m, m.showToast("a route check is already running", toastInfo)
	}
	src := m.opts.Source
	if src == nil {
		return m, nil
	}
	m.checking, m.checkStart = true, m.opts.Now()
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		rows, err := src.CheckRoutes(ctx)
		return checkDoneMsg{rows, err}
	}
}

// runDoctor is d: the Doctor section, with every check run again.
func (m Model) runDoctor() (tea.Model, tea.Cmd) {
	m.setSection(secDoctor)
	if m.doctoring {
		return m, nil
	}
	src := m.opts.Source
	if src == nil {
		return m, nil
	}
	m.doctoring, m.checkStart = true, m.opts.Now()
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		checks, err := src.Doctor(ctx)
		return doctorDoneMsg{checks, err}
	}
}

// copySelected is y: the selected host or name to the clipboard (OSC 52).
func (m Model) copySelected() (tea.Model, tea.Cmd) {
	it := m.selected()
	if it == nil || it.copy == "" {
		return m, m.showToast("nothing to copy here", toastError)
	}
	return m, tea.Batch(m.showToast("copied "+it.copy, toastInfo), tea.SetClipboard(it.copy))
}

// readOnly is why an action cannot run, or "".
func (m Model) readOnly(what string) string {
	if !m.opts.ReadOnly {
		return ""
	}
	why := m.opts.ReadOnlyWhy
	if why == "" {
		why = "actions need root: run sudo ngitool"
	}
	if what != "" {
		return why + " (" + what + ")"
	}
	return why
}

// ── actions ──────────────────────────────────────────────────────────────────

// action runs a section's key: a, e, x, u, b, l, r.
func (m Model) action(k string) (tea.Model, tea.Cmd) {
	act, why := m.actionFor(k)
	if why != "" {
		return m, m.showToast(why, toastError)
	}
	return m.launch(act)
}

// launch runs an action: a confirm first when it destroys something, the
// rebuild modal for b, else the command at once.
func (m Model) launch(act action) (tea.Model, tea.Cmd) {
	if act.write {
		if why := m.readOnly(""); why != "" {
			return m, m.showToast(why, toastError)
		}
	}
	switch {
	case act.rebuild != "":
		m.mode, m.rebuild, m.rebuildN = modeRebuild, act.rebuild, false
		return m, nil
	case act.danger:
		m.mode = modeConfirm
		m.confirm = confirmation{title: act.title, body: act.body, args: act.args}
		return m, nil
	}
	return m, m.exec(act.args)
}

func (m Model) confirmed() (tea.Model, tea.Cmd) {
	args := m.confirm.args
	m.mode, m.confirm = modeList, confirmation{}
	return m, m.exec(args)
}

func (m Model) rebuildNow() (tea.Model, tea.Cmd) {
	args := []string{"app", "rebuild", m.rebuild}
	if m.rebuildN {
		args = append(args, "--no-cache")
	}
	m.mode = modeList
	return m, m.exec(args)
}

// exec hands the terminal to `ngitool <args>`, then refreshes.
func (m Model) exec(args []string) tea.Cmd {
	if m.opts.Run != nil {
		return m.opts.Run(args)
	}
	if m.opts.Command == nil {
		return m.showToast("cannot run ngitool from here", toastError)
	}
	c := m.opts.Command(args...)
	return tea.Exec(&pauseCmd{cmd: c, ascii: m.theme.ASCII}, func(err error) tea.Msg { return execDoneMsg{args, err} })
}

// ── mouse ────────────────────────────────────────────────────────────────────

func (m Model) mouseWheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	up := msg.Button == tea.MouseWheelUp
	mo := msg.Mouse()
	switch {
	case m.mode == modeHelp:
		if up {
			m.helpOff = max(0, m.helpOff-1)
		} else {
			m.helpOff++
		}
	case m.mode == modeDetail || m.lay.detail.has(mo.X, mo.Y):
		if up {
			m.detailOff = max(0, m.detailOff-1)
		} else {
			m.detailOff++
		}
	case m.mode == modeList:
		if up {
			m.move(-1)
		} else {
			m.move(1)
		}
	}
	return m, nil
}

// mouseClick: a tab switches section; a row selects, and on the selected
// row opens, as Enter does; the detail panel takes focus.
func (m Model) mouseClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft || m.mode != modeList || m.barOn {
		return m, nil
	}
	mo := msg.Mouse()
	if mo.Y == m.lay.tabs.y && m.lay.tabs.h > 0 {
		for i, r := range m.lay.tabHits {
			if mo.X >= r[0] && mo.X < r[1] {
				m.setSection(section(i))
				return m, nil
			}
		}
		return m, nil
	}
	if m.lay.detail.has(mo.X, mo.Y) {
		m.focusDetail = true
		return m, nil
	}
	lr := m.lay.list
	if !lr.has(mo.X, mo.Y) {
		return m, nil
	}
	m.focusDetail = false
	i := m.offset[m.section] + mo.Y - (lr.y + 1)
	if mo.Y <= lr.y || mo.Y >= lr.y+lr.h-1 || i < 0 || i >= len(m.rows) {
		return m, nil
	}
	if i == m.cursor[m.section] {
		return m.open()
	}
	m.cursor[m.section] = i
	m.detailOff = 0
	return m, nil
}

// ── test hooks ───────────────────────────────────────────────────────────────

// WithData feeds data in directly, as a load would; tests use it.
func (m Model) WithData(d *Data) Model {
	m.setData(d)
	m.toast, m.pulses = toast{}, map[string]time.Time{}
	m.syncLayout()
	return m
}

// Resize sets the terminal size, as a WindowSizeMsg would.
func (m Model) Resize(w, h int) Model {
	m.width, m.height = w, h
	m.bar.SetWidth(max(8, w-8))
	m.syncLayout()
	return m
}

// newInput is a plain text input styled from the palette; the cursor does
// not blink, so an open bar keeps no timer running.
func (m Model) newInput(prompt, value string) textinput.Model {
	in := textinput.New()
	st := in.Styles()
	plain := textinput.StyleState{Placeholder: lipgloss.NewStyle().Faint(true)}
	st.Focused, st.Blurred = plain, plain
	st.Cursor.Blink = false
	in.SetStyles(st)
	in.Prompt = prompt
	in.SetValue(value)
	in.CursorEnd()
	return in
}
