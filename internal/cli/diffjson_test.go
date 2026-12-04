package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiffJSON(t *testing.T) {
	e, buf, conf, _ := routeWorld(t)
	run(t, e, buf, ExitOK, "instance", "adopt", "ctr:front", "--yes")
	run(t, e, buf, ExitOK, "route", "add", "app.example.com", "--to", "container:web-1:3000", "--yes")

	var d diffJSON
	out := run(t, e, buf, ExitOK, "diff", "--json")
	if err := json.Unmarshal([]byte(out), &d); err != nil || !d.UpToDate || d.Diff != "" || d.Instance != "ctr:front" {
		t.Fatalf("up to date: %v %s", err, out)
	}
	if err := os.Remove(filepath.Join(conf, "ngitool/upstreams/app_example_com.conf")); err != nil {
		t.Fatal(err)
	}
	out = run(t, e, buf, ExitOK, "diff", "--json")
	d = diffJSON{}
	if err := json.Unmarshal([]byte(out), &d); err != nil || d.UpToDate || d.Added != 1 || !strings.Contains(d.Diff, "app_example_com.conf") {
		t.Fatalf("missing file: %v %s", err, out)
	}
	if strings.Contains(d.Diff, "\x1b[") {
		t.Error("--json diff must be plain text")
	}
}
