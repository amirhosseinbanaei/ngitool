package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/amirhosseinbanaei/NgiTool/internal/compose"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// checkRoutesPools validates every pool and route of the current state
// against today's containers, not only the ones a change touches: a
// container that joined the shared network later with the same name
// (RP-25), an app whose files are gone (DOCK-10), the same target twice in
// a pool. These are live problems nothing else reports until the next edit
// of that pool is refused.
func checkRoutesPools(ctx context.Context, e *env) CheckResult {
	st, err := model.Load(e.paths)
	if err != nil {
		return CheckResult{ui.StatusFail, err.Error(), "fix or move " + e.paths.State}
	}
	if len(st.Pools) == 0 && len(st.Routes) == 0 {
		return CheckResult{Status: ui.StatusOK, Detail: "no routes yet"}
	}
	rep := e.report(ctx, false, false)
	ctrs, _ := appContainers(ctx)
	var errs, warns []string
	var fix string
	seen := map[string]bool{}
	addErr := func(s, f string) {
		if !seen[s] {
			seen[s] = true
			errs = append(errs, s)
			if fix == "" {
				fix = f
			}
		}
	}
	for i := range st.Pools {
		p := &st.Pools[i]
		for _, pr := range model.CheckPool(st, rep, p) {
			if pr.IsError() {
				addErr(p.Name+": "+problemText(pr), pr.Fix)
			}
		}
		for _, d := range poolDuplicates(rep, *p) {
			addErr(p.Name+": the same target twice ("+d+")", "ngitool pool member rm "+p.Name+" <member>")
		}
		for _, m := range p.Members {
			if m.App == "" {
				continue
			}
			a := st.App(m.App)
			switch {
			case a == nil:
				addErr(p.Name+": "+m.Label()+" belongs to app "+m.App+", which is not linked any more (DOCK-10)", "ngitool app link <path>, or ngitool pool member rm "+p.Name+" "+m.Label())
			case compose.Check(*a, ctrs).Status == compose.NetMissing:
				addErr(p.Name+": routes to app "+m.App+", whose compose files are gone (DOCK-10)", "ngitool rm --app "+m.App+", or re-link it: ngitool app unlink "+m.App+" && ngitool app link <new path>")
			}
		}
	}
	for i := range st.Routes {
		r := &st.Routes[i]
		for _, pr := range model.CheckRoute(st, rep, r) {
			if pr.IsError() {
				addErr(r.ID+": "+problemText(pr), pr.Fix)
			} else if pr.Level == model.LevelWarn && r.Enabled {
				warns = append(warns, r.ID+": "+problemText(pr))
			}
		}
	}
	switch {
	case len(errs) > 0:
		return CheckResult{ui.StatusFail, strings.Join(errs, "; "), fix}
	case len(warns) > 0:
		return CheckResult{ui.StatusWarn, strings.Join(warns, "; "), "ngitool route check"}
	}
	return CheckResult{Status: ui.StatusOK, Detail: fmt.Sprintf("%d routes, %d pools, no problems", len(st.Routes), len(st.Pools))}
}

func problemText(p model.Problem) string {
	msg := strings.TrimSpace(p.Msg)
	if p.Code != "" && !strings.Contains(msg, "("+p.Code+")") {
		msg += " (" + p.Code + ")"
	}
	return msg
}
