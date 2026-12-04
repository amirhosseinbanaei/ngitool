package cli

import (
	"strings"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/apply"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

// The undo that `instance release` prints must actually work: rollback
// needs an adopted instance, so it is adopt first, then rollback to the
// snapshot taken before the release.
func TestReleaseUndoHintWorks(t *testing.T) {
	e, buf, _, _ := routeWorld(t)
	run(t, e, buf, ExitOK, "instance", "adopt", "ctr:front", "--yes")
	run(t, e, buf, ExitOK, "route", "add", "app.example.com", "--to", "container:web-1:3000", "--yes")
	out := run(t, e, buf, ExitOK, "--no-color", "instance", "release", "ctr:front", "--yes")
	if !strings.Contains(out, "ngitool instance adopt ctr:front, then ngitool rollback") {
		t.Fatalf("release must name the working undo:\n%s", out)
	}
	run(t, e, buf, ExitFail, "rollback", "ctr:front", "--yes") // not adopted: refused, as the hint says

	run(t, e, buf, ExitOK, "instance", "adopt", "ctr:front", "--yes")
	snaps, err := apply.Snapshots(e.paths.Backups, "ctr:front")
	if err != nil {
		t.Fatal(err)
	}
	name := ""
	for _, s := range snaps {
		if s.Summary == "instance release ctr:front" {
			name = s.Name()
		}
	}
	if name == "" {
		t.Fatal("no snapshot taken before the release")
	}
	run(t, e, buf, ExitOK, "rollback", "ctr:front", name, "--yes")
	st, _ := model.Load(e.paths)
	if st.Route("app.example.com") == nil {
		t.Errorf("the route is back after adopt + rollback:\n%s", buf)
	}
}
