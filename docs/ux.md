# NgiTool terminal UX rules

`internal/ui` implements these rules. Every command follows them. When a
command needs something the kit does not have, add it to the kit rather than
styling text by hand in the command.

## 1. One theme, semantic roles

Colours exist only in `internal/ui/theme.go`, as seven roles with
light/dark values (the background is asked once, only when colour is on),
plus the dashboard's palettes in `internal/ui/palette.go` (section 13):

| Role | Used for |
|---|---|
| `Accent` | the tool name, the focused option, answers, running spinners, info |
| `OK` | ✔ marks, success lines, "N selected" |
| `Warn` | ! marks, badges, warnings, the Explain panel |
| `Err` | ✖ marks and error messages |
| `Muted` | hints, notes, keys in plan blocks, help descriptions |
| `Key` | flags and commands the user should type |
| `Danger` | irreversible actions (bold) |

Commands call `ui.Accent(s)`, `ui.Muted(s)` and so on. A raw escape code or
lipgloss colour outside `theme.go` and `palette.go` is a bug. Cursor control (hiding the
cursor, redrawing a spinner line) also lives only in `internal/ui`.

## 2. Plain output is the same output

Styling is off with `NO_COLOR` (any value), `TERM=dumb`, `--no-color`, or when
stdout is not a terminal. The text stays the same: same symbols (✔ ! ✖ ● ○ │
→), same layout, same words. Spinners and redraws are terminal-only: off a
terminal a task prints only its final ✔/✖ line and a step list prints one
line per finished step.

## 3. Width

- Widths are measured on visible cells (escape codes ignored, wide runes count
  two).
- Tables align every column and truncate only the last one to the terminal
  width, ending in `…`. A cut cell loses its styling rather than leave an
  escape sequence open.
- Under 60 columns (`ui.Narrow()`): option hints and tree hints drop first,
  labels never do; help puts each note on its own line under its command;
  the banner drops its tagline.

## 4. Components

| Component | Function | Shape |
|---|---|---|
| Banner | `Banner(version, status)` | `NgiTool  v0.1.0  <status line>` |
| Heading | `Heading(title, note)` | blank line, bold title, muted note |
| Table | `Table(rows, opts)` / `PrintTable` | aligned columns, last one truncated |
| Plan | `Plan(title, pairs)` | "here is what will happen": muted keys, values |
| Task | `Task(label, fn)` | spinner, elapsed seconds after 3 s, collapses to ✔/✖ + label |
| Steps | `Steps(title, steps)` | ✔ done · spinner running · ○ pending · – skipped after a failure |
| Callout | `Callout(kind, title, body)` | info ℹ, warn !, danger ✖, tip ★ with a coloured bar |
| Explain | `Explain(what, affects, undo)` | three rows: What it does / What it affects / How to undo |
| Diff | `UnifiedDiff(a, b, …)` + `Diff(text)` | unified diff, + green, − red, @@ accent |
| Tree | `Tree(node)` | server → location → upstream with ├─ └─ │ |
| Check line | `CheckLine(status, label, detail, fix)` | ✔/!/✖ label detail, `→ fix` below when not ok |

Log lines: `Step` (•), `Info` (ℹ), `Done` (✔), `Warning` (!), `Fail` (✖, to
stderr), `Hint` (muted, indented).

## 5. Prompts

All prompts are huh v2 fields wrapped in one Bubble Tea v2 model
(`runField`) that gives them the same behaviour:

- **Collapse.** A finished prompt leaves exactly one line:
  `✔ question › answer`.
- **Esc goes back** one level (`ui.ErrBack`). The root menu quits on Esc.
  While a filter box is open, Esc closes the filter first.
- **Ctrl-C** restores the terminal and exits 130 (`ui.ErrInterrupted`;
  outside prompts a SIGINT handler does the same).
- **Footer** of muted key hints under every prompt.

| Prompt | Function | Notes |
|---|---|---|
| Select | `Select(SelectOpts)` | label / badge / hint columns; `Disabled: "reason"` rows show the reason and cannot be picked; `Sep("Group")` headings |
| Filterable select | `SelectOpts{Filter: true}` | opens with the type-to-filter box; `/` opens it in any select |
| Manual entry | `SelectOpts{Manual: &Manual{…}}` | appends `✎ Enter it manually…`, which opens a validated input; Esc from it returns to the list |
| Multiselect | `MultiSelect(MultiOpts)` | space toggles, `a` all, `n` none, live "N selected"; a heading toggles its whole group; disabled rows never tick |
| Input | `Input(InputOpts)` | validation runs as you type; `Default` fills an empty answer; `Secret` masks |
| Confirm | `Confirm(question, note, default)` | yes/no |
| Danger confirm | `ConfirmTyped(question, name)` | the user types the resource's name |

**Typing is the last resort.** Every list NgiTool builds from what it found
(instances, containers, compose services, hosts) ends with the manual-entry
row. A bare text input as the first step of a flow is a design bug.

## 6. Non-interactive rule

Every prompt has a flag. Commands ask through three helpers in `ui/ask.go`:

- `Need(what, flag)` before asking for a value: off a terminal it returns a
  `MissingError` ("missing shell: pass bash|zsh|fish …"), which the CLI prints
  with the help command and exit code 2.
- `Sure(yes, …)` for confirmations: `--yes` skips it; off a terminal without
  `--yes` it fails naming `--yes` (it never assumes yes).
- `SureDanger(yes, force, …)` for irreversible actions: only `--yes --force`
  together skip the typed confirm.

`--json` on every list or inspect command prints only JSON (no styling, no
spinner, no update notice) on stdout.

## 7. Errors and exit codes

| Code | Meaning |
|---|---|
| 0 | done |
| 1 | failed, or cancelled (Esc / "No") — "cancelled — nothing changed" |
| 2 | usage: unknown command or flag, missing value off a terminal |
| 10 | `update --check`: a newer release exists |
| 130 | interrupted with Ctrl-C |

Errors print as `✖ first line`, then the remaining lines muted and indented
(for example the last 12 lines of a failed command's output). An error says
what to do next whenever there is a next step: the flag to pass, the command
to run, the file to fix.

## 8. Before changing anything

A mutating flow shows a Plan block, an Explain panel when the action is
destructive or easy to misunderstand (restart, recreate, rebuild, down,
downgrade, purge), then asks. It holds the state lock while it writes.

## 9. Instances

`scan` shows one card per nginx; `instances` is the compact table; `inspect`
is a Plan block plus a Tree.

- **Kind icon**: ◆ edge · ⌂ host · ◫ compose · ▣ container.
- **State dot**: `OK` ● running · `Warn` ● stopped · `Muted` ○ defined.
- **Badges**: `[front door]` in `OK`; another manager in `Warn` (`[swag]`).
- **Capability chips**: ✔ read ✔ test ✔ reload ✔ write in `OK`, or ○ in
  `Muted` with `name: reason` on its own line below. A true capability that
  could be misread (a `:ro` mount, a single-file mount) gets a muted note.
- **Findings** are grouped Errors, Warnings, Notes; each is a check line
  whose fix hint follows `→`, with the edge-case ID muted at the end.
- **Tree targets** are coloured by reachability: `OK` reachable, `Err`
  missing or no shared network, `Warn` nothing listening; unknown stays plain.
  Every node's hint ends with its file:line.

## 10. Routes, pools and changes

- **Every change** shows a Plan block (what will exist), then the diff
  grouped by file with one summary line ("2 files changed, 1 added, 0
  removed"), then asks. Removals show the cascade first and an Explain panel.
- **Edge-case IDs** end every refusal and warning, muted: `… (LB-02)`; the
  fix follows on its own line after `→`.
- **Health**: `OK` ● reached its upstream, `Err` ✖ answered 502/503/504 or
  did not answer, `Muted` ○ not probed yet. The symbols differ so plain
  output keeps the meaning.
- **`route ls`** is a Tree per instance: host (TLS and port-80 mode as the
  hint) → path → target or pool summary, with the last probe's status.
- **The wizard** types only the hostname; everything else is a select or
  the target checklist, whose rows are cut to one line (never wrapped) and
  list targets on a shared network first.
- **nginx -t failures** print nginx's lines muted, then the named file:line
  with two lines around it and the offending line marked `❯` in `Err`.

## 11. Apps

- **The link checklist** is grouped Running now, Stopped, Never started,
  Other users' projects, Already linked. A row is the state dot and name,
  a badge (the owner for other users, else `nginx`), then services, a `!
  0.0.0.0:…` chip in `Warn` and the path (`~user/…`), all cut to one line.
  Broken, already linked and reserved (the edge stack) rows are disabled
  with the reason. The last row is "✎ Enter a compose file path
  manually…", an input that shows what the path holds as it is typed.
- **The file checklist** lists files in merge order with their role (base,
  override, `<word>` variant, from the label) and says once: later files
  override earlier ones.
- **Every lifecycle action** prints the Explain panel, the service and
  option checklists (each option one line; dangerous ones carry a `danger`
  badge), then "Will run:" with each command in `Key`, then asks. Output
  lines carry the service name in a rotating role colour (`ui.Series`)
  and `│`; the summary table follows.
- **Network chip** of an app: `OK` ✔ ok · `Err` ✖ detached / missing ·
  `Warn` ! lines missing · `Warn` ○ stopped · `Muted` ○ not attached. A
  detached app, or one whose lines are missing, always gets the one-line why
  and `→ fix: ngitool app fix <app>`.
- **In-place compose edits** (attach, detach, fix, inline, externalize,
  unlink): a heading `Edit <file>` with what the change does, the unified
  diff (`ui.Diff`, indented), then the confirm — `--yes` skips it, off a
  terminal it fails naming `--yes` (section 6); unlink and externalize show
  the file in their plan and ask once. `--dry-run` (inline) prints every diff
  and "dry run — not written". Afterwards `✔ Edited <file>  backup <path>`
  and one muted line with the plain compose command that now keeps the
  service on its network, and "commit the change in the project". A refused
  edit (anchors, merge keys, flow style) prints "Paste this into <file>
  yourself" with the snippet in `Accent`, and fails naming why.
- **Every line NgiTool writes into a compose file** ends with `# ngitool`
  (`# ngitool: edge network` or `# ngitool: externalized config` on key lines,
  `# ngitool: was "<line>"` on a list item turned into a map entry). Nothing
  else in the file changes.
- **The builder prune** after a `--no-cache` rebuild is one more line in
  "Will run:" (`docker builder prune -f`), streamed like a step, then
  `✔ Build cache pruned: <size> reclaimed`; a failure is a `Warning`.

## 12. Edge stack, certificates, DNS, migration

- **Days left** (`ui.DaysLeft`): `Err` under 14 days or expired ("expired
  2d ago"), `Warn` under 30, `OK` otherwise; over two years it reads "15
  years left". A certificate whose file is missing shows `✖` and the reason
  instead.
- **Access logs** (`edge logs`): the status code alone is coloured — 5xx
  `Err`, 4xx `Warn`, 3xx `Accent`, 2xx `OK`; with a host only its lines.
- **No DNS credentials**: NgiTool never asks for a DNS token and never
  changes a record. After a route is applied it prints one `Hint` naming
  the record to make — `DNS: app.example.com need an A record →
  203.0.113.10, proxied (orange cloud) in Cloudflare — NgiTool does not
  change DNS`. `rm` names the hosts whose records can go.
- **Which DNS a domain is on** is asked once per domain as a select —
  "Which DNS is example.com on?" — with the host its public NS records name
  preselected and the name servers in the note; the answer is recorded with
  the domain. On Cloudflare a second select asks whether the host is
  proxied (orange) or DNS only (grey). `--dns-host` and `--dns` answer both
  off a terminal.
- **Origin CA import**: the dashboard steps are printed as a numbered list
  (SSL/TLS → Origin Server → Create Certificate, hostnames, 15 years, PEM,
  Full (strict)); then two multi-line paste fields — certificate, private
  key — each accepting the PEM or the path of a file holding it. The key's
  field never echoes back into the summary line.
- **Zone certificates**: route add says in one collapsed line which
  certificate it took — `✔ Certificate › example.com-zone-origin (zone
  certificate of example.com, origin)` — and asks only before issuing or
  importing or replacing one (a Plan block: name, kind, names, files).
  `cert consolidate` prints the plan as a table (ZONE, TRUST, CERTIFICATE,
  ROUTES), the routes that keep their certificate and why, and the
  certificates left unused; `--dry-run` ends there.
- **Kinds that cannot be used** stay in the certificate select, disabled
  with the reason (the domain is on another DNS host, DNS-only host, a
  wildcard over HTTP-01, no certbot on the host), so the
  user learns what would enable them.
- **doctor** lists its DNS & certificates checks under their own
  sub-heading: domains (DNS host recorded vs what the NS records say, Origin
  CA off Cloudflare), routes not on their zone's certificate, expiry within
  21 days.
- **Removal** shows the cascade as a Plan block, then an Explain panel when
  more than the target goes; what becomes unused is a checklist with
  certificates pre-ticked, and what stays is named afterwards with the
  command that deletes it.
- **Migration** prints the mapping as one table (KIND, NGINX-EDGE, NGITOOL,
  NOTE), the dry run as a Plan block, each difference as where / now / then
  / why, warnings, blockers with their fix, and ends with exactly one line:
  `✔ safe to migrate` or `✖ N blockers`.

## 13. The dashboard

`ngitool` with no arguments on a terminal, and `ngitool tui`, open the
full-screen dashboard (`internal/tui`, Bubble Tea v2). Off a terminal
`ngitool` prints the help; `ngitool tui` refuses. `TERM=dumb` gets the
classic menu (`ngitool menu`).

- **One theme system.** Three palettes — `ngitool` (the CLI's accent blue),
  `teal`, `violet` — each with a dark and a light variant, in
  `internal/ui/palette.go` next to `theme.go` (no hex value anywhere else).
  Status roles (`OK`, `Warn`, `Err`, `Key`, `Danger`) are the CLI's own
  colours in every palette, so a state reads the same in each. Text and
  Muted are 4.5:1 or more on the background and on Surface; borders,
  status and accent 3:1 (TestContrast). Surface (the selected row, modals)
  is drawn only after the terminal reported its background.
- **Plain parity.** Without colour (NO_COLOR, `--no-color`, TERM=dumb) the
  screen is the same: hierarchy from bold, faint and reverse, meaning from
  the symbols. ASCII mode (TERM=dumb, `NGITOOL_ASCII=1`) swaps every symbol
  and border for ASCII.
- **Layout by width.** Under 60 columns one panel at a time (Enter opens
  the detail full-screen); 60–99 the detail below the list; 100 and wider
  the list (45 %) left, the detail right. Under 16 rows the header and the
  command bar are one line each. No "too small" screen: every line is cut
  and padded to the width, at every size from 40×12 up (TestEveryWidth).
- **Components.** Rounded panels with the title in the top edge and a
  position (`3/12`) in the bottom one; the focused panel's border in Accent.
  A header with the live counts and the freshness (`↻ 2s ago`, or the
  spinner and what runs); a tab row `1 Overview 2 Routes …` whose number is
  `Err` when the section has an error; list rows of a symbol, a name, a
  muted middle and a right-aligned state; a detail grid of muted labels and
  values with `Problems` (edge-case ID, `→ fix`) at the end.
- **Symbols** are the CLI's: health `●` up · `✖` down · `◍` stale · `○` not
  checked · `–` disabled; the app chip of section 11; `✔ ! ✖` for checks;
  instance kinds `◆ ⌂ ◫ ▣`.
- **The command bar.** `/` or `:` opens it on a command with a popup of up
  to 8 matches (prefix first, then fuzzy); Tab completes, Enter runs, Esc
  leaves; an error stays under the bar. Any other printable key that is not
  a shortcut opens it as a live filter of the current list.
- **Modals** are centred, Accent-bordered: help (`?`), the destructive
  confirm — `[ No ]` focused by default, `y` or `→` + Enter to go on — and
  the rebuild choice (`--no-cache` or not, No by default).
- **Motion.** The spinner (100 ms) only while a route check or doctor runs;
  a 3 s pulse on a row whose health turns bad, with a 4 s toast (a rounded
  mini-panel at 100+ columns, else the right end of the footer). The
  animation tick runs only while something moves. No pulses without colour
  or with `NGITOOL_REDUCED_MOTION=1`.
- **Actions are commands.** Every action launches `ngitool <args>` with the
  terminal handed over (`tea.Exec`): the child clears the screen, prints
  `$ ngitool <args>`, runs its own prompts, and ends with `✔`/`✖ exit N` and
  "press any key to return to the dashboard". The dashboard then refreshes.
  Destructive ones (`x`: route rm, app unlink, pool rm, cert rm, domain rm,
  instance release) open the confirm modal first. Ctrl-C inside a
  launched command stops only that command.
- **Read-only.** Without root the header says `read-only · actions need
  root`, the footer says `read-only`, and every action that would change
  something answers with a toast naming why (`actions need root: run sudo
  ngitool`); reading (logs, doctor, theme, copy) still works.
- **Empty state.** With nothing managed yet, Overview and Routes show the
  logo (a front door fanning out to three upstreams, box-drawing or ASCII,
  dropped under 12 rows) and "No routes yet" with the next keys.
