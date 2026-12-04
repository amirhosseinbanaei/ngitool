package apply

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdoptableRefusesBlocksAndChangedDirectives(t *testing.T) {
	wrote := "server {\n    listen 80;\n    location / {\n        proxy_pass http://x;\n        proxy_read_timeout 120s;\n    }\n}\n"
	cases := map[string]struct {
		disk string
		ok   bool
	}{
		"added header":        {strings.Replace(wrote, "proxy_read_timeout 120s;", "proxy_read_timeout 120s;\n        add_header X-A b;", 1), true},
		"added block":         {strings.Replace(wrote, "    location / {", "    location /health { return 200 \"ok\"; }\n    location / {", 1), false},
		"multi-line block":    {strings.Replace(wrote, "    location / {", "    location /health {\n        return 200 \"ok\";\n    }\n    location / {", 1), false},
		"changed directive":   {strings.Replace(wrote, "120s", "600s", 1), false},
		"duplicate directive": {strings.Replace(wrote, "proxy_read_timeout 120s;", "proxy_read_timeout 120s;\n        proxy_read_timeout 600s;", 1), false},
		"new directive":       {strings.Replace(wrote, "proxy_read_timeout 120s;", "proxy_read_timeout 120s;\n        client_body_buffer_size 1m;", 1), true},
	}
	for name, c := range cases {
		err := adoptable(wrote, c.disk)
		if (err == nil) != c.ok {
			t.Errorf("%s: adoptable = %v, want ok=%v", name, err, c.ok)
		}
	}
}

// A hand-added location block must never be flattened into the route's
// main location (it would answer every request).
func TestDriftAdoptOfABlockIsRefused(t *testing.T) {
	f := newFixture(t)
	if _, err := f.run(f.next("app.example.com", "container:web-1:3000"), Opts{Yes: true}); err != nil {
		t.Fatal(err)
	}
	srv := filepath.Join(f.conf, "ngitool/servers/app.example.com.conf")
	b, _ := os.ReadFile(srv)
	i := strings.Index(string(b), "    location /")
	if i < 0 {
		t.Fatalf("no location in:\n%s", b)
	}
	edited := string(b[:i]) + "    location /health {\n        return 200 \"ok\";\n    }\n" + string(b[i:])
	if err := os.WriteFile(srv, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	f.ask.drift = DriftAdopt
	_, err := f.run(f.next("b.example.com", "container:web-2:3000"), Opts{Yes: true})
	if !errors.Is(err, ErrAborted) || !strings.Contains(f.out.String(), "adds or changes a block") {
		t.Fatalf("adopt of a block: %v\n%s", err, f.out)
	}
	if r := f.st.Route("app.example.com"); len(r.Extra) != 0 {
		t.Errorf("nothing may be adopted: %q", r.Extra)
	}
	if after, _ := os.ReadFile(srv); string(after) != edited {
		t.Error("the hand edit must stay on disk untouched after the refusal")
	}
}
