package cli

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/apply"
	"github.com/amirhosseinbanaei/NgiTool/internal/discover"
	"github.com/amirhosseinbanaei/NgiTool/internal/driver"
	"github.com/amirhosseinbanaei/NgiTool/internal/execx"
)

type orderLog struct {
	mu     sync.Mutex
	events []string
}

func (o *orderLog) add(s string) { o.mu.Lock(); o.events = append(o.events, s); o.mu.Unlock() }

type orderDriver struct {
	okDriver
	log *orderLog
}

func (d *orderDriver) Test(ctx context.Context) (driver.Result, error) {
	d.log.add("nginx -t")
	return d.okDriver.Test(ctx)
}

type downRunner struct {
	*dockerFake
	log  *orderLog
	fail bool
}

func (r downRunner) Run(ctx context.Context, name string, args []string, o execx.Opts) execx.Result {
	if len(args) > 0 && args[len(args)-1] == "down" {
		r.log.add("down")
		if r.fail {
			return execx.Result{Code: 1, Stderr: "Error response from daemon: boom"}
		}
	}
	return r.dockerFake.Run(ctx, name, args, o)
}

// `rm --app` stops the app only after nginx stopped routing to it, and a
// failed `down` is an error, not a warning that exits 0.
func TestRemoveAppStopsContainersAfterNginx(t *testing.T) {
	for _, fail := range []bool{false, true} {
		e, buf, _, dir, f := appWorld(t)
		log := &orderLog{}
		prevDeps := newDeps
		newDeps = func(e *env, in *discover.Instance) apply.Deps {
			return apply.Deps{Paths: e.paths, Driver: &orderDriver{log: log}, Prober: okProbe{}, Ask: cliAsker{}}
		}
		t.Cleanup(func() { newDeps = prevDeps })
		run(t, e, buf, ExitOK, "app", "link", dir, "--name", "shop")
		run(t, e, buf, ExitOK, "instance", "adopt", "ctr:front", "--yes")
		run(t, e, buf, ExitOK, "route", "add", "shop.example.com", "--to", "app:shop/web:3000", "--connect", "--yes")

		appRunner = downRunner{dockerFake: f, log: log, fail: fail}
		log.events = nil
		want := ExitOK
		if fail {
			want = ExitFail
		}
		out := run(t, e, buf, want, "rm", "--app", "shop", "--force", "--yes", "--purge")
		got := strings.Join(log.events, ",")
		if !strings.HasPrefix(got, "nginx -t") || !strings.HasSuffix(got, "down") {
			t.Errorf("fail=%v: down must come after nginx accepted the change: %s\n%s", fail, got, out)
		}
		if fail && !strings.Contains(out, "still running: shop") {
			t.Errorf("a failed down must be reported:\n%s", out)
		}
		if st := loadState(t, e); st.App("shop") != nil || len(st.Routes) != 0 {
			t.Errorf("fail=%v: state must be saved after nginx accepted: apps %v routes %v", fail, st.Apps, st.Routes)
		}
	}
}
