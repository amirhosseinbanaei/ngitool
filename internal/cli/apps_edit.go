package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/amirhosseinbanaei/NgiTool/internal/compose"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// Compose networks in place (prompt 7): an attached service's network
// lines, and an externalized config's mount, live in the project's own
// compose file as lines marked "# ngitool", so a plain docker compose up
// keeps the service on its nginx network.

// composeBackups is where the originals of edited compose files go.
func (e *env) composeBackups(app string) string {
	return filepath.Join(e.paths.Lib, "compose-backups", app)
}

// composeEdit is one change to one of an app's compose files.
type composeEdit struct {
	path  string
	ed    *compose.Edit
	what  string   // one line for the heading
	files []string // the -f list to validate with; nil = the app's
}

// writeCompose shows the diff, asks (unless confirmed; --yes skips it, off
// a terminal it needs --yes), validates the project with `docker compose
// config -q` as it is and with the new content in a temporary file beside
// the original, keeps a backup, writes in place with the file's owner and
// mode, validates again and puts the backup back when that fails.
func (e *env) writeCompose(ctx context.Context, b compose.Bin, a compose.App, c composeEdit, confirmed, dry bool) error {
	if c.ed == nil || !c.ed.Changed {
		return nil
	}
	ui.Heading("Edit "+c.path, c.what)
	ui.Plain(indentBlock(ui.Diff(ui.UnifiedDiff(c.path, c.path, string(c.ed.Before), string(c.ed.After)))))
	if dry {
		ui.Hint("dry run — not written, not validated")
		return nil
	}
	if !confirmed {
		if ok, err := ui.Sure(e.yes, "Write this change to "+filepath.Base(c.path)+"?", "the original is kept in "+e.composeBackups(a.Name)); err != nil || !ok {
			if err == nil {
				err = errCancelled
			}
			return err
		}
	}
	p := a.Compose()
	if c.files != nil {
		p.Files = c.files
	}
	if err := compose.ConfigCheck(ctx, appRunner, b, p); err != nil {
		return fmt.Errorf("docker compose config fails on %s as it is, so NgiTool leaves %s alone — fix that first:\n%s", a.Name, c.path, tailOf(err))
	}
	if err := compose.CheckWith(ctx, appRunner, b, p, c.path, c.ed.After); err != nil {
		return fmt.Errorf("with this change docker compose config would fail — nothing was written:\n%s", tailOf(err))
	}
	backup, err := compose.WriteInPlace(c.path, c.ed.Before, c.ed.After, e.composeBackups(a.Name), time.Now())
	if err != nil {
		return fmt.Errorf("writing %s: %w", c.path, err)
	}
	if err := compose.ConfigCheck(ctx, appRunner, b, p); err != nil {
		if rerr := compose.Restore(c.path, backup); rerr != nil {
			return fmt.Errorf("docker compose config failed after writing %s, and putting the original back failed too (%v) — copy it back by hand: cp %s %s\n%s", c.path, rerr, backup, c.path, tailOf(err))
		}
		return fmt.Errorf("docker compose config failed after writing %s; the original is back:\n%s", c.path, tailOf(err))
	}
	ui.Done("Edited " + c.path + ui.Muted("  backup "+backup))
	return nil
}

func tailOf(err error) string {
	var re *compose.ReadError
	if errors.As(err, &re) {
		return re.Tail
	}
	return err.Error()
}

// netEdit computes the marked network lines of service: in at.File, else
// in the file that defines its image or build.
func (e *env) netEdit(a compose.App, service string, at compose.Attach) (composeEdit, error) {
	file := at.File
	if file == "" {
		f, err := compose.ServiceFile(a.OwnFiles(e.paths.Overrides), service)
		if err != nil {
			return composeEdit{}, err
		}
		file = f
	}
	src, err := os.ReadFile(file)
	if err != nil {
		return composeEdit{}, err
	}
	ed, err := compose.AddNetwork(src, compose.NetSpec{Service: service, Network: at.Network, Alias: at.Alias, Key: at.Key, Keys: at.Keys})
	if err != nil {
		return composeEdit{path: file}, err
	}
	return composeEdit{path: file, ed: ed, what: service + " joins " + at.Network + " as " + at.Alias}, nil
}

// refused prints the snippet to paste when NgiTool will not edit a file.
func refused(err error, file, snippet string) error {
	var re *compose.RefusedError
	if !errors.As(err, &re) {
		return err
	}
	ui.Heading("Paste this into "+file+" yourself", "NgiTool will not guess: "+re.Why)
	for _, l := range strings.Split(snippet, "\n") {
		ui.Plain("    " + ui.Accent(l))
	}
	return errors.New("NgiTool leaves " + file + " alone: " + re.Why + " — paste the lines above")
}

// plainUp is the plain compose command that now keeps the service on its
// network, as typed in the project's directory.
func plainUp(a compose.App, overrides string) string {
	files := a.OwnFiles(overrides)
	if len(files) == 1 && filepath.Dir(files[0]) == a.WorkingDir && contains(compose.FileNames, filepath.Base(files[0])) {
		return "docker compose up -d"
	}
	parts := []string{"docker compose"}
	for _, f := range files {
		if rel, err := filepath.Rel(a.WorkingDir, f); err == nil && !strings.HasPrefix(rel, "..") {
			f = rel
		}
		parts = append(parts, "-f "+shellWord(f))
	}
	return strings.Join(append(parts, "up -d"), " ")
}

func shellWord(s string) string {
	if strings.ContainsAny(s, " '\"$`\\") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}

// stripEdits are the edits removing every marked line of the app: its
// attached services' network lines and its externalized mounts.
func (e *env) stripEdits(a compose.App) ([]composeEdit, error) {
	byFile := map[string][]byte{}
	orig := map[string][]byte{}
	var order []string
	do := func(file string, fn func([]byte) (*compose.Edit, error)) error {
		cur, ok := byFile[file]
		if !ok {
			b, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			cur, orig[file] = b, b
			order = append(order, file)
		}
		ed, err := fn(cur)
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		byFile[file] = ed.After
		return nil
	}
	for _, svc := range sortedKeys(a.Attached) {
		if at := a.Attached[svc]; at.File != "" && !at.Manual {
			if err := do(at.File, func(b []byte) (*compose.Edit, error) { return compose.RemoveNetwork(b, svc) }); err != nil {
				return nil, err
			}
		}
	}
	for _, svc := range sortedKeys(a.Mounts) {
		for _, m := range a.Mounts[svc] {
			if m.File != "" {
				if err := do(m.File, func(b []byte) (*compose.Edit, error) { return compose.RemoveMount(b, svc) }); err != nil {
					return nil, err
				}
			}
		}
	}
	var out []composeEdit
	for _, f := range order {
		ed := &compose.Edit{Before: orig[f], After: byFile[f], Changed: string(orig[f]) != string(byFile[f])}
		if ed.Changed {
			out = append(out, composeEdit{path: f, ed: ed, what: "NgiTool's lines removed"})
		}
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- detach ----------------------------------------------------------------

func appDetachCmd(e *env) *cobra.Command {
	var later, verbose, force bool
	c := &cobra.Command{
		Use:   "detach <app> <service>",
		Short: "take a service off its nginx network: NgiTool's lines leave the compose file",
		Long: "Removes exactly the lines NgiTool added to the project's compose file for the service (marked\n" +
			"\"# ngitool\"; a list it turned into a map comes back as the list), shows the diff first and keeps a\n" +
			"backup, then recreates the service (up -d --no-deps) so it leaves the network. Refused while routes\n" +
			"reach the service through its alias, unless --force.",
		Annotations: map[string]string{annSynopsis: "detach <app> <service> [--later] [--force]"},
		Args:        maxArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			a, err := pickApp(st, args, "Detach a service of which app?")
			if err != nil {
				return err
			}
			service := ""
			if len(args) == 2 {
				service = args[1]
			} else {
				if err := ui.Need("service", "<service>"); err != nil {
					return err
				}
				var opts []ui.Option
				for _, s := range sortedKeys(a.Attached) {
					opts = append(opts, ui.Option{Value: s, Label: s, Hint: a.Attached[s].Network + " as " + a.Attached[s].Alias})
				}
				if len(opts) == 0 {
					ui.Info(a.Name + " has no attached service")
					return nil
				}
				if service, err = ui.Select(ui.SelectOpts{Title: "Which service?", Options: opts}); err != nil {
					return err
				}
			}
			at, ok := a.Attached[service]
			if !ok {
				return &UsageError{Msg: service + " of " + a.Name + " is not attached — see: ngitool app show " + a.Name}
			}
			if routes := st.RoutesToApp(*a, service); len(routes) > 0 && !force {
				return problemErr(model.Problem{Code: "DOCK-07", Msg: strings.Join(routes, ", ") + " reach " + service + " through " + at.Alias + ": they would answer 502 once it leaves " + at.Network,
					Fix: "remove them first (ngitool route rm <route>), or pass --force"})
			}
			b, err := e.composeBin(ctx)
			if err != nil {
				return err
			}
			if at.Manual || at.File == "" {
				ui.Hint("NgiTool wrote no lines for " + service + ": remove the ones you pasted (or the override) yourself")
			} else {
				src, err := os.ReadFile(at.File)
				if err != nil {
					return err
				}
				ed, err := compose.RemoveNetwork(src, service)
				if err != nil {
					return fmt.Errorf("%s: %w", at.File, err)
				}
				if err := e.writeCompose(ctx, b, *a, composeEdit{path: at.File, ed: ed, what: service + " leaves " + at.Network}, false, false); err != nil {
					return err
				}
			}
			updated, err := e.updateApp(ctx, a.Name, func(x *compose.App) error {
				delete(x.Attached, service)
				return nil
			})
			if err != nil {
				return err
			}
			ui.Done("Detached " + service + " of " + a.Name + ui.Muted("  (it stays on "+at.Network+" until it is recreated)"))
			if later {
				ui.Hint("recreate it later: ngitool app recreate " + a.Name + " " + service)
				return nil
			}
			steps := compose.Steps(compose.Recreate, compose.Opts{NoDeps: true}, []string{service})
			e.printWillRun(b, updated.Compose(), steps)
			run := e.yes
			if !run && ui.CanPrompt() {
				if run, err = ui.Confirm("Recreate "+service+" now so it leaves "+at.Network+"?", "", true); err != nil {
					return err
				}
			}
			if !run {
				ui.Hint("recreate it later: ngitool app recreate " + a.Name + " " + service)
				return nil
			}
			return e.runSteps(ctx, b, *updated, compose.Recreate, steps, []string{service}, verbose)
		},
	}
	c.Flags().BoolVar(&later, "later", false, "do not recreate the service now")
	c.Flags().BoolVar(&force, "force", false, "detach even while routes reach the service")
	c.Flags().BoolVar(&verbose, "verbose", false, "raw compose output")
	return c
}

// ---- inline ----------------------------------------------------------------

func appInlineCmd(e *env) *cobra.Command {
	var all, dry bool
	c := &cobra.Command{
		Use:   "inline [app…]",
		Short: "move an app's old override file into its own compose file",
		Long: "Apps linked before prompt 7 (or migrated from nginx-edge) still run with an override file:\n" +
			"/var/lib/ngitool/overrides/<app>.yaml or apps/<app>/edge.override.yaml as the last -f. inline reads\n" +
			"its networks, aliases and mounts, writes the same as marked lines into the project's compose file\n" +
			"(diff first, a backup kept, docker compose config before and after), drops the override from the\n" +
			"app and deletes it once the check passed. Nothing is recreated: the containers are on the network\n" +
			"already, and a plain docker compose up now keeps them there.",
		Annotations: map[string]string{annSynopsis: "inline [app…|--all] [--dry-run] [--yes]"},
		Args:        cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			var names []string
			for _, a := range st.Apps {
				if len(a.Overrides(e.paths.Overrides)) > 0 {
					names = append(names, a.Name)
				}
			}
			switch {
			case len(args) > 0:
				for _, n := range args {
					if st.App(n) == nil {
						return &UsageError{Msg: "no app " + n + " — see: ngitool app ls"}
					}
				}
				names = args
			case all:
			case len(names) == 0:
			case len(names) > 1:
				if err := ui.Need("app", "<app>… or --all"); err != nil {
					return err
				}
				var opts []ui.Option
				for _, n := range names {
					opts = append(opts, ui.Option{Value: n, Label: n, Hint: strings.Join(st.App(n).Overrides(e.paths.Overrides), ", ")})
				}
				if names, err = ui.MultiSelect(ui.MultiOpts{Title: "Inline which apps?", Options: opts, Selected: names}); err != nil {
					return err
				}
			}
			if len(names) == 0 {
				ui.Done("no app uses an override file")
				return nil
			}
			b, err := e.composeBin(ctx)
			if err != nil {
				return err
			}
			var failed []string
			for _, n := range names {
				if err := e.inlineApp(ctx, b, n, dry); err != nil {
					ui.Fail(n + ": " + err.Error())
					failed = append(failed, n)
				}
			}
			if len(failed) > 0 {
				return fmt.Errorf("not inlined: %s", strings.Join(failed, ", "))
			}
			return nil
		},
	}
	c.Flags().BoolVar(&all, "all", false, "every app that still uses an override file")
	c.Flags().BoolVar(&dry, "dry-run", false, "print every diff, change nothing")
	return c
}

// inlineApp moves one app's override files into its compose files.
func (e *env) inlineApp(ctx context.Context, b compose.Bin, name string, dry bool) error {
	a, err := e.loadApp(name)
	if err != nil {
		return err
	}
	ovs := a.Overrides(e.paths.Overrides)
	if len(ovs) == 0 {
		ui.Done(name + " uses no override file")
		return nil
	}
	ui.Heading("Inline "+name, strings.Join(ovs, ", "))
	own := a.OwnFiles(e.paths.Overrides)
	if len(own) == 0 {
		return errors.New("the app has no compose file of its own besides the override")
	}
	// Everything is computed first: one refusal leaves the app as it is.
	cur, orig := map[string][]byte{}, map[string][]byte{}
	var order []string
	attached := map[string]compose.Attach{}
	mounts := map[string][]compose.Mount{}
	for _, ov := range ovs {
		raw, err := os.ReadFile(ov)
		if err != nil {
			return err
		}
		o, err := compose.ReadOverride(raw)
		if err != nil {
			return fmt.Errorf("%s: %v", ov, err)
		}
		for _, svc := range o.Names() {
			s := o.Services[svc]
			file, err := compose.ServiceFile(own, svc)
			if err != nil {
				return err
			}
			if _, ok := cur[file]; !ok {
				if cur[file], err = os.ReadFile(file); err != nil {
					return err
				}
				orig[file] = cur[file]
				order = append(order, file)
			}
			for _, n := range s.Nets {
				at := compose.Attach{Network: n.Network, Alias: n.Alias, Keys: s.Keys, Key: n.Key, File: file}
				ed, err := compose.AddNetwork(cur[file], compose.NetSpec{Service: svc, Network: n.Network, Alias: n.Alias, Key: n.Key, Keys: s.Keys})
				if err != nil {
					return refused(err, file, compose.ManualSnippet(svc, at))
				}
				at.Key = ed.Key
				cur[file], attached[svc] = ed.After, at
			}
			for _, m := range s.Mounts {
				ed, err := compose.AddMount(cur[file], compose.MountSpec{Service: svc, Source: m.Source, Target: m.Target, ReadOnly: m.ReadOnly})
				if err != nil {
					return refused(err, file, compose.ManualMountSnippet(svc, m))
				}
				m.File = file
				cur[file], mounts[svc] = ed.After, append(mounts[svc], m)
			}
		}
	}
	for _, f := range order {
		ed := &compose.Edit{Before: orig[f], After: cur[f], Changed: string(orig[f]) != string(cur[f])}
		if err := e.writeCompose(ctx, b, *a, composeEdit{path: f, ed: ed, what: "the lines of " + strings.Join(ovs, ", "), files: own}, false, dry); err != nil {
			return err
		}
	}
	if dry {
		ui.Hint("then the app drops " + strings.Join(ovs, ", ") + ", which is deleted")
		return nil
	}
	if _, err := e.updateApp(ctx, name, func(x *compose.App) error {
		if x.Attached == nil && len(attached) > 0 {
			x.Attached = map[string]compose.Attach{}
		}
		for svc, at := range attached {
			if old, ok := x.Attached[svc]; ok && len(at.Keys) == 0 {
				at.Keys = old.Keys
			}
			x.Attached[svc] = at
		}
		if x.Mounts == nil && len(mounts) > 0 {
			x.Mounts = map[string][]compose.Mount{}
		}
		for svc, ms := range mounts {
			x.Mounts[svc] = ms
		}
		x.Files, x.LegacyOverride = own, ""
		return nil
	}); err != nil {
		return err
	}
	for _, ov := range ovs {
		if raw, err := os.ReadFile(ov); err == nil {
			_ = os.MkdirAll(e.composeBackups(name), 0o700)
			_ = os.WriteFile(filepath.Join(e.composeBackups(name), time.Now().UTC().Format("20060102T150405Z")+"-"+filepath.Base(ov)), raw, 0o600)
		}
		if err := os.Remove(ov); err != nil && !os.IsNotExist(err) {
			ui.Warning("could not delete " + ov + ": " + err.Error())
		} else {
			ui.Done("Deleted " + ov + ui.Muted("  (a copy is in "+e.composeBackups(name)+")"))
		}
	}
	a, _ = e.loadApp(name)
	ui.Info("nothing recreated: the running containers are on their network already")
	if a != nil {
		ui.Hint("a plain `" + plainUp(*a, e.paths.Overrides) + "` in " + a.WorkingDir + " now keeps them there — commit the change in the project")
	}
	return nil
}

// ---- doctor ----------------------------------------------------------------

// checkOverrides lists apps that still run with an override file.
func checkOverrides(_ context.Context, e *env) CheckResult {
	st, err := model.Load(e.paths)
	if err != nil {
		return CheckResult{ui.StatusFail, err.Error(), "fix or move " + e.paths.State}
	}
	var on []string
	for _, a := range st.Apps {
		if len(a.Overrides(e.paths.Overrides)) > 0 {
			on = append(on, a.Name)
		}
	}
	if len(on) == 0 {
		return CheckResult{Status: ui.StatusOK, Detail: "none: attached services' lines are in their compose files"}
	}
	return CheckResult{ui.StatusWarn, strings.Join(on, ", ") + " still on an override file: a plain docker compose up drops their services off the nginx network (DOCK-07)", "ngitool app inline --all"}
}

// stripApp removes every marked line of an app (rm --app, after nginx
// took the change): a failure is a warning naming the file, the removal
// itself went through.
func (e *env) stripApp(ctx context.Context, a compose.App) {
	edits, err := e.stripEdits(a)
	if err == nil && len(edits) > 0 {
		var b compose.Bin
		if b, err = e.composeBin(ctx); err == nil {
			for _, c := range edits {
				if werr := e.writeCompose(ctx, b, a, c, true, false); werr != nil {
					ui.Warning(werr.Error())
				}
			}
		}
	}
	if err != nil {
		ui.Warning(a.Name + ": NgiTool's lines stay in its compose files: " + err.Error())
	}
}

// splitOverride separates override files NgiTool no longer writes from a
// -f list (a label's config_files): the project's own files, and the last
// override found, kept as the app's legacy override for `app inline`.
func (e *env) splitOverride(files []string) ([]string, string) {
	var own []string
	legacy := ""
	for _, f := range files {
		if compose.IsOverrideFile(f, e.paths.Overrides) {
			legacy = f
		} else {
			own = append(own, f)
		}
	}
	return own, legacy
}
