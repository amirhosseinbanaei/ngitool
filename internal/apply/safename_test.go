package apply

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSafeNamesDoNotCollide(t *testing.T) {
	a, b := SafeName("compose:a/b_c"), SafeName("compose:a_b/c")
	if a == b {
		t.Fatalf("both ids map to %s", a)
	}
	if SafeName("plain-name_1.x") != "plain-name_1.x" {
		t.Error("an id that is already a safe name stays as it is")
	}
}

// legacySnapshot writes a snapshot where versions before the hashed
// SafeName put it: backups/<legacy name>/<time>/.
func legacySnapshot(t *testing.T, backups, instance string, at time.Time) {
	t.Helper()
	scratch := t.TempDir()
	m, err := takeSnapshot(scratch, instance, at, "s", "c", nil, nil, filepath.Join(scratch, "none.json"))
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(backups, legacySafeName(instance))
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(m.Dir, filepath.Join(base, filepath.Base(m.Dir))); err != nil {
		t.Fatal(err)
	}
}

// Snapshots of older versions are still listed and rotated, and a snapshot
// of another instance that shares the legacy name is not.
func TestSnapshotsReadLegacyDirsFilteredByInstance(t *testing.T) {
	backups := t.TempDir()
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	legacySnapshot(t, backups, "compose:a/b_c", now)
	legacySnapshot(t, backups, "compose:a_b/c", now.Add(time.Second)) // same legacy dir
	if _, err := takeSnapshot(backups, "compose:a/b_c", now.Add(2*time.Second), "s", "c", nil, nil, filepath.Join(backups, "none.json")); err != nil {
		t.Fatal(err)
	}
	got, err := Snapshots(backups, "compose:a/b_c")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want the new and the legacy snapshot of this instance, got %d", len(got))
	}
	if !got[0].At.After(got[1].At) {
		t.Error("newest first across both directories")
	}
	for _, m := range got {
		if m.Instance != "compose:a/b_c" {
			t.Errorf("listed another instance's snapshot: %s", m.Instance)
		}
	}
	rotate(backups, "compose:a/b_c", 1)
	if got, _ := Snapshots(backups, "compose:a/b_c"); len(got) != 1 {
		t.Errorf("rotation trims legacy snapshots too: %d left", len(got))
	}
	if other, _ := Snapshots(backups, "compose:a_b/c"); len(other) != 1 {
		t.Errorf("the other instance keeps its snapshot: %d", len(other))
	}
}
