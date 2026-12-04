package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/amirhosseinbanaei/NgiTool/internal/apply"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

func TestRouteCheckProbesNowAndFailsOn502(t *testing.T) {
	e, buf, _, _ := routeWorld(t)
	run(t, e, buf, ExitOK, "instance", "adopt", "ctr:front", "--yes")
	run(t, e, buf, ExitOK, "route", "add", "app.example.com", "--to", "container:web-1:3000", "--yes")
	run(t, e, buf, ExitOK, "route", "add", "api.example.com", "--to", "container:web-2:3000", "--yes")

	prev := probeWith
	t.Cleanup(func() { probeWith = prev })
	probeWith = func(_ context.Context, tg apply.Target) apply.Probe {
		if tg.Host == "api.example.com" {
			return apply.Probe{Route: tg.Route, URL: "http://api.example.com/", Status: 502, At: time.Now(), Took: 3 * time.Millisecond}
		}
		return apply.Probe{Route: tg.Route, URL: "http://app.example.com/", Status: 200, Reached: true, At: time.Now()}
	}

	out := run(t, e, buf, ExitFail, "--no-color", "route", "check")
	if !strings.Contains(out, "api.example.com") || !strings.Contains(out, "502") || !strings.Contains(out, "1 of 2 routes failed") {
		t.Errorf("route check table:\n%s", out)
	}
	out = run(t, e, buf, ExitOK, "status", "app.example.com", "--json")
	var rows []routeCheckJSON
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 || !rows[0].OK || rows[0].Status != 200 {
		t.Fatalf("status <host> --json: %v %s", err, out)
	}
	h := apply.LoadHealth(e.paths.Cache)
	if h.Routes["api.example.com"].Status != 502 {
		t.Errorf("route check must store its probes: %+v", h.Routes)
	}
	run(t, e, buf, ExitUsage, "route", "check", "nope.example.com")
}

func TestRouteLsMarksStaleProbes(t *testing.T) {
	now := time.Now()
	old := apply.Probe{Status: 200, Reached: true, At: now.Add(-48 * time.Hour)}
	if !staleProbe(old, now) || staleProbe(apply.Probe{At: now.Add(-time.Hour)}, now) {
		t.Fatal("stale is older than 24 h")
	}
	if h := probeHint(old, now); !strings.Contains(h, "stale") {
		t.Errorf("hint must say stale: %q", h)
	}
	if h := probeHint(apply.Probe{Err: "dial tcp 127.0.0.1:443: connect: connection refused", At: now}, now); !strings.Contains(h, "refused") {
		t.Errorf("a probe without a status shows its error: %q", h)
	}
}

func TestPruneHealthDropsRemovedRoutesAndMembers(t *testing.T) {
	st := &model.State{
		Routes: []model.Route{{ID: "a.example.com", Pool: "a"}},
		Pools:  []model.Pool{{Name: "a", Members: []model.Member{{Kind: model.KindContainer, Ref: "web", Port: 3000}}}},
	}
	m := st.Pools[0].Members[0]
	h := &apply.Health{
		Routes:  map[string]apply.Probe{"a.example.com": {}, "gone.example.com": {}},
		Members: map[string]apply.MemberHealth{"a " + m.Label(): {}, "gone web:1": {}},
	}
	pruneHealth(h, st)
	if len(h.Routes) != 1 || len(h.Members) != 1 {
		t.Errorf("prune kept %v %v", h.Routes, h.Members)
	}
}
