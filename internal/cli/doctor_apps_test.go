package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/compose"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// A detached app must not hide another app whose files are gone.
func TestDoctorAppsReportsDetachedAndMissingTogether(t *testing.T) {
	e, buf, _, dir, f := appWorld(t)
	_ = buf
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.MkdirAll(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	st := &model.State{Apps: []compose.App{
		{Name: "shop", Project: "shop", WorkingDir: dir, Files: []string{filepath.Join(dir, "compose.yaml")},
			Attached: map[string]compose.Attach{"web": {Network: "edge", Alias: "shop-web", Manual: true}}},
		{Name: "seuil", Project: "seuil", WorkingDir: filepath.Join(gone, "x"), Files: []string{filepath.Join(gone, "x", "compose.yaml")}},
	}}
	if err := model.Save(e.paths, st); err != nil {
		t.Fatal(err)
	}
	f.ps = "shop-web-1\tshop-web\trunning\tUp\tshop_default\t\tshop\tweb\t" + dir + "\t" + filepath.Join(dir, "compose.yaml") + "\n"
	r := checkApps(context.Background(), e)
	if r.Status != ui.StatusFail || !strings.Contains(r.Detail, "shop") || !strings.Contains(r.Detail, "seuil") || !strings.Contains(r.Detail, "DOCK-10") {
		t.Errorf("doctor apps: %+v", r)
	}
}
