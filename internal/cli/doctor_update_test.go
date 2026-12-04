package cli

import (
	"strings"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
	"github.com/amirhosseinbanaei/NgiTool/internal/update"
	"github.com/amirhosseinbanaei/NgiTool/internal/version"
)

func withVersion(t *testing.T, v string) {
	t.Helper()
	old := version.Version
	version.Version = v
	t.Cleanup(func() { version.Version = old })
}

func TestDoctorUpdateVerdictNamesPrereleasesInsteadOfNoReleases(t *testing.T) {
	e, _ := sandbox(t)
	rs := []update.Release{{Tag: "v1.0.0-test.2"}, {Tag: "v1.0.0-test.1", Prerelease: true}}

	withVersion(t, "v1.0.0")
	r := updateVerdict(rs, e)
	if r.Status != ui.StatusWarn || !strings.Contains(r.Detail, "2 releases, all prereleases (channel stable)") {
		t.Errorf("stable build: %+v", r)
	}

	withVersion(t, "v1.0.0-test.1")
	r = updateVerdict(rs, e)
	if r.Status != ui.StatusWarn || !strings.Contains(r.Detail, "update available: v1.0.0-test.2") {
		t.Errorf("prerelease build: %+v", r)
	}

	withVersion(t, "v1.0.0-test.2")
	r = updateVerdict(rs, e)
	if r.Status != ui.StatusOK || !strings.Contains(r.Detail, "up to date (v1.0.0-test.2), following prereleases") {
		t.Errorf("current prerelease: %+v", r)
	}

	if r := updateVerdict(nil, e); !strings.Contains(r.Detail, "no releases yet") {
		t.Errorf("empty list: %+v", r)
	}
}
