package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// An app whose container is routed by name, with nothing attached, counts
// its routes and says it is unverified instead of plain "not attached".
func TestAppLsCountsContainerRoutesAsUnverified(t *testing.T) {
	e, buf, _, dir, f := appWorld(t)
	run(t, e, buf, ExitOK, "app", "link", dir, "--name", "shop")
	run(t, e, buf, ExitOK, "instance", "adopt", "ctr:front", "--yes")
	run(t, e, buf, ExitOK, "route", "add", "shop.example.com", "--to", "container:web-1:3000", "--yes")
	// web-1 belongs to the shop project by its labels.
	f.ps = "web-1\tshop-web\trunning\tUp\tapp\t\tshop\tweb\t" + dir + "\t" + dir + "/compose.yaml\n"

	out := run(t, e, buf, ExitOK, "app", "ls", "--json")
	var views []appJSON
	if err := json.Unmarshal([]byte(out), &views); err != nil || len(views) != 1 {
		t.Fatalf("app ls --json: %v %s", err, out)
	}
	if len(views[0].Routes) != 1 || !views[0].Unverified {
		t.Errorf("routes %v unverified %v", views[0].Routes, views[0].Unverified)
	}
	out = run(t, e, buf, ExitOK, "--no-color", "app", "ls")
	if !strings.Contains(out, "routed, unverified") || !strings.Contains(out, "app attach shop") {
		t.Errorf("app ls:\n%s", out)
	}
}
