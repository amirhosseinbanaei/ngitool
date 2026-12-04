package nginxconf

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// glob(3) without GLOB_PERIOD never matches a leading dot: editor swap
// files and interrupted writes in sites-enabled/ are not config.
func TestIncludeGlobSkipsDotfilesLikeNginx(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"nginx.conf":               "http { include sites-enabled/*; include extra/.*.conf; }\n",
		"sites-enabled/app":        "server { server_name app; }\n",
		"sites-enabled/.app.swp":   "garbage {\n",
		"sites-enabled/.x.tmp-123": "server { server_name phantom; }\n",
		"extra/.explicit.conf":     "server { server_name explicit; }\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := Load(FileSource{Container: true, Mounts: []Mount{{Dest: "/etc/nginx", Source: dir}}}, "/etc/nginx/nginx.conf")
	var names []string
	for _, s := range Summarize(c.Tree).Servers {
		names = append(names, s.NameList())
	}
	if len(c.Errors) > 0 || !reflect.DeepEqual(names, []string{"app", "explicit"}) {
		t.Fatalf("servers %v errors %v", names, c.Errors)
	}
	d := DumpSource{"/c/main.conf": "include /c/conf.d/*.conf;\n", "/c/conf.d/a.conf": "", "/c/conf.d/.b.conf": ""}
	if got, _ := d.Glob("/c/conf.d/*.conf"); !reflect.DeepEqual(got, []string{"/c/conf.d/a.conf"}) {
		t.Errorf("dump glob: %v", got)
	}
	if !hiddenMatch("/etc/nginx/conf.d/*.conf", "/etc/nginx/conf.d/.a.conf") || hiddenMatch("/etc/nginx/conf.d/.*", "/etc/nginx/conf.d/.a") {
		t.Error("hiddenMatch")
	}
}
