package edge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func assetBody(t *testing.T, path string) string {
	t.Helper()
	for _, a := range Upgradable() {
		if a.Path == path {
			return string(a.Body)
		}
	}
	t.Fatalf("no upgradable asset %s", path)
	return ""
}

func TestHardenedAssets(t *testing.T) {
	compose := assetBody(t, "compose.yaml")
	if strings.Contains(compose, "renew --quiet") {
		t.Error("certbot renew must not be --quiet: failures would never reach docker logs")
	}
	for _, want := range []string{"./data/letsencrypt-log:/var/log/letsencrypt", "no-new-privileges:true"} {
		if !strings.Contains(compose, want) {
			t.Errorf("compose.yaml lacks %q", want)
		}
	}
	if n := strings.Count(compose, "no-new-privileges:true"); n != 2 {
		t.Errorf("no-new-privileges on %d services, want nginx and certbot", n)
	}
	tls := assetBody(t, "conf/conf.d/tls.conf")
	ciphers := ""
	for _, line := range strings.Split(tls, "\n") {
		if strings.HasPrefix(line, "ssl_ciphers ") {
			ciphers = line
		}
	}
	for _, s := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(ciphers, "ssl_ciphers "), ";"), ":") {
		if !strings.HasPrefix(s, "ECDHE-") || !(strings.Contains(s, "GCM") || strings.Contains(s, "CHACHA20")) {
			t.Errorf("tls.conf suite %q is not forward-secret AEAD", s)
		}
	}
	if ciphers == "" {
		t.Error("tls.conf sets no ssl_ciphers")
	}
	start := assetBody(t, "conf/start.sh")
	if !strings.Contains(start, "periodic reload skipped") || strings.Contains(start, "[emerg]") {
		t.Errorf("start.sh must report a skipped reload (and not as [emerg], which apply reads as a failed reload):\n%s", start)
	}
}

// A stack written by an older NgiTool gets the new assets offered by
// upgrade-assets (Outdated), and init creates data/letsencrypt-log.
func TestOlderStackSeesTheHardenedAssetsAsUpgrades(t *testing.T) {
	dir := t.TempDir()
	if _, err := Write(dir); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(Layout{dir}.LELog()); err != nil || !st.IsDir() {
		t.Errorf("data/letsencrypt-log: %v", err)
	}
	old := "ssl_protocols TLSv1.2 TLSv1.3;\nssl_prefer_server_ciphers off;\n"
	if err := os.WriteFile(filepath.Join(dir, "conf", "conf.d", "tls.conf"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range Outdated(dir) {
		if d.Path == "conf/conf.d/tls.conf" && strings.Contains(d.New, "ssl_ciphers") {
			found = true
		}
	}
	if !found {
		t.Error("an old tls.conf is not offered as an upgrade")
	}
}
