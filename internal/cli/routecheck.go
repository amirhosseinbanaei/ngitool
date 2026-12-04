package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/amirhosseinbanaei/NgiTool/internal/apply"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/render"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// StaleAfter is how old a stored probe may be before `route ls` calls it
// stale: the dot then says what was true then, not now.
const StaleAfter = 24 * time.Hour

// routeCheckJSON is one row of `route check --json`.
type routeCheckJSON struct {
	Route    string `json:"route"`
	Instance string `json:"instance"`
	Target   string `json:"target"`
	URL      string `json:"url,omitempty"`
	Status   int    `json:"status,omitempty"`
	TookMS   int64  `json:"tookMs"`
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	Skipped  string `json:"skipped,omitempty"`
}

// checkRoutes probes every enabled route (or the ones named, by id or by
// host) through its instance, records the result in health.json and
// returns one row per route. It reads nginx and state; it writes nothing
// but the health cache.
func (e *env) checkRoutes(ctx context.Context, names []string) ([]routeCheckJSON, error) {
	st, err := model.Load(e.paths)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, n := range names {
		want[strings.TrimSuffix(strings.ToLower(n), "/")] = true
	}
	var ids []string
	for _, id := range routeIDs(st) {
		r := st.Route(id)
		if !r.Enabled {
			continue
		}
		if len(want) > 0 && !want[r.ID] && !want[r.Host] {
			continue
		}
		ids = append(ids, id)
	}
	if len(names) > 0 && len(ids) == 0 {
		return nil, &UsageError{Msg: "no enabled route matches " + strings.Join(names, ", "), Cmd: "ngitool route check"}
	}
	rep := e.report(ctx, false, false)
	h := apply.LoadHealth(e.paths.Cache)
	var out []routeCheckJSON
	for _, id := range ids {
		r := st.Route(id)
		row := routeCheckJSON{Route: id, Instance: r.Instance, Target: model.Describe(st.Pool(r.Pool))}
		in := lookupInstance(rep, r.Instance)
		if in == nil {
			row.Error = "instance " + r.Instance + " not found by the last scan"
			out = append(out, row)
			continue
		}
		facts := render.GatherFacts(rep, in, st.Adopted(in.ID))
		ts, skipped := apply.ProbeTargets(st, in, []string{id}, facts.HTTPPort, facts.HTTPSPort)
		for _, sk := range skipped {
			row.Skipped = sk.Skipped
			row.OK = true // nothing to judge: not a failure
		}
		for _, t := range ts {
			pr := probeWith(ctx, t)
			h.Routes[id] = pr
			row.URL, row.Status, row.TookMS, row.Error = pr.URL, pr.Status, pr.Took.Milliseconds(), pr.Err
			row.OK = pr.Reached && pr.Err == ""
		}
		out = append(out, row)
	}
	pruneHealth(h, st)
	h.Save(e.paths.Cache)
	return out, nil
}

func routeCheckCmd(e *env) *cobra.Command {
	return routeCheckLike(e, "check [host…]", "probe every route now through its instance; exit 1 on 502/503/504", "check [host…] [--json]", nil)
}

// statusCmd is `ngitool status`: the same live probe as `route check`.
func statusCmd(e *env) *cobra.Command {
	return routeCheckLike(e, "status [host…]", "probe every route now (same as route check)", "status [host…] [--json]",
		map[string]string{annGroup: "routes"})
}

func routeCheckLike(e *env, use, short, syn string, ann map[string]string) *cobra.Command {
	var asJSON bool
	annotations := map[string]string{annSynopsis: syn}
	for k, v := range ann {
		annotations[k] = v
	}
	c := &cobra.Command{
		Use:         use,
		Short:       short,
		Long:        "Requests every enabled route (or the hosts named) through its own instance with its Host header,\nnow, and stores the result for `route ls`. Exits 1 when a route answers 502, 503 or 504 or cannot\nbe reached, so it fits a cron job or a monitor. Changes nothing in nginx.",
		Annotations: annotations,
		RunE: func(cmd *cobra.Command, args []string) error {
			rows, err := e.checkRoutes(cmd.Context(), args)
			if err != nil {
				return err
			}
			failed := 0
			for _, r := range rows {
				if !r.OK {
					failed++
				}
			}
			if asJSON {
				if rows == nil {
					rows = []routeCheckJSON{}
				}
				if err := printJSON(rows); err != nil {
					return err
				}
				if failed > 0 {
					return &ExitError{Code: ExitFail}
				}
				return nil
			}
			if len(rows) == 0 {
				ui.Info("no enabled routes to check")
				return nil
			}
			ui.PrintTable(checkRows(rows), ui.TableOpts{Indent: 2, Header: []string{"", "ROUTE", "TARGET", "STATUS", "TIME", "DETAIL"}})
			ui.Plain("")
			if failed > 0 {
				return &ExitError{Code: ExitFail, Msg: fmt.Sprintf("%d of %d routes failed", failed, len(rows))}
			}
			ui.Done(fmt.Sprintf("%d routes reached their upstream", len(rows)))
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "machine-readable output")
	return c
}

func checkRows(rows []routeCheckJSON) [][]string {
	var out [][]string
	for _, r := range rows {
		sym, status, took, detail := ui.OK(ui.SymDot), "–", "–", ""
		switch {
		case r.Skipped != "":
			sym, detail = ui.Muted(ui.SymRing), ui.Muted(r.Skipped)
		case !r.OK:
			sym = ui.Err(ui.SymErr)
			detail = r.Error
		}
		if r.Status > 0 {
			status = strconv.Itoa(r.Status)
			if !r.OK {
				status = ui.Err(status)
			}
		}
		if r.Skipped == "" && (r.Status > 0 || r.Error != "") {
			took = strconv.FormatInt(r.TookMS, 10) + " ms"
		}
		out = append(out, []string{sym, r.Route, r.Target, status, took, detail})
	}
	return out
}

// pruneHealth drops cached probes of routes and members that no longer
// exist, so health.json does not grow forever and `route ls` never shows
// a dot for something that was removed.
func pruneHealth(h *apply.Health, st *model.State) {
	for id := range h.Routes {
		if st.Route(id) == nil {
			delete(h.Routes, id)
		}
	}
	live := map[string]bool{}
	for _, p := range st.Pools {
		for _, m := range p.Members {
			live[p.Name+" "+m.Label()] = true
		}
	}
	for k := range h.Members {
		if !live[k] {
			delete(h.Members, k)
		}
	}
}

// staleProbe says whether a stored probe is older than StaleAfter.
func staleProbe(pr apply.Probe, now time.Time) bool {
	return !pr.At.IsZero() && now.Sub(pr.At) > StaleAfter
}
