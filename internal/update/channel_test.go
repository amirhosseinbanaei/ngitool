package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// GitHub marks v1.0.0-test.2 "Latest" (prerelease=false) although its tag
// is a semver prerelease: a stable view finds nothing, a binary that is
// itself a prerelease must still see it and anything newer.
func TestPickFollowsPrereleasesFromAPrereleaseBuild(t *testing.T) {
	rs := []Release{{Tag: "v1.0.0-test.2"}, {Tag: "v1.0.0-test.1", Prerelease: true}}
	if _, ok := Pick(rs, false, "v1.0.0"); ok {
		t.Error("a stable build on the stable channel picked a prerelease")
	}
	if r, ok := Pick(rs, false, "v1.0.0-test.1"); !ok || r.Tag != "v1.0.0-test.2" {
		t.Errorf("prerelease build: %v %v, want v1.0.0-test.2", r.Tag, ok)
	}
	if r, ok := Pick(rs, true, "v1.0.0"); !ok || r.Tag != "v1.0.0-test.2" {
		t.Errorf("prerelease channel: %v %v", r.Tag, ok)
	}
	if n := CountPre(rs); n != 2 {
		t.Errorf("CountPre = %d", n)
	}
	stable := append([]Release{{Tag: "v1.0.0"}}, rs...)
	if r, _ := Pick(stable, false, "v1.0.0-test.2"); r.Tag != "v1.0.0" {
		t.Errorf("v1.0.0 must win over its prereleases, got %s", r.Tag)
	}
}

func TestCheckURLAllowsOnlyHTTPSAndLoopbackHTTP(t *testing.T) {
	for _, ok := range []string{"https://api.github.com/x", "http://127.0.0.1:18765/releases.json", "http://localhost:1/x", "http://[::1]:8/x"} {
		if err := CheckURL(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://mirror.example.com/x", "ftp://x/y", "file:///etc/passwd", "http://127.0.0.1.evil.com/x", "::"} {
		if err := CheckURL(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestPlainHTTPMirrorAndHTTPSDowngradeAreRefused(t *testing.T) {
	c := &Client{ReleasesURL: "http://mirror.example.com/releases.json", HTTP: &http.Client{Timeout: time.Second}}
	var ie *InsecureURLError
	if _, err := c.Releases(context.Background()); !errors.As(err, &ie) {
		t.Fatalf("plain http mirror: %v", err)
	}
	// A loopback server redirecting to a non-loopback http URL: the
	// redirect is refused before any request leaves.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://downgrade.example.com/x.tar.gz", http.StatusFound)
	}))
	defer srv.Close()
	c = &Client{ReleasesURL: srv.URL + "/releases", HTTP: &http.Client{Timeout: time.Second}}
	if _, err := c.Releases(context.Background()); !errors.As(err, &ie) {
		t.Fatalf("redirect to plain http: %v", err)
	}
}
