package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/discover"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

func renderCase(t *testing.T, pools []model.Pool, routes []model.Route) (Output, error) {
	t.Helper()
	rep, in := world(t, discover.KindContainer, "nginx/1.30.5")
	a, err := Plan(in)
	if err != nil {
		t.Fatal(err)
	}
	st := &model.State{Instances: []model.Adopted{a}}
	for _, p := range pools {
		p.Instance = in.ID
		st.Pools = append(st.Pools, p)
	}
	for _, r := range routes {
		r.Instance = in.ID
		st.Routes = append(st.Routes, r)
	}
	for i := range st.Pools {
		for j := range st.Pools[i].Members {
			model.ResolveMember(rep, in, &st.Pools[i].Members[j])
		}
	}
	return Render(st, GatherFacts(rep, in, &st.Instances[0]))
}

func TestSlugIsInjective(t *testing.T) {
	if Slug("/api/v1") == Slug("/api-v1") {
		t.Fatalf("/api/v1 and /api-v1 share %s", Slug("/api/v1"))
	}
	if Slug("/api/v1") != "api-v1" || Slug("/admin") != "admin" {
		t.Errorf("paths without - keep their old file name: %s %s", Slug("/api/v1"), Slug("/admin"))
	}
	if !strings.HasPrefix(Slug("/api-v1"), "api-v1@") {
		t.Errorf("hashed slug: %s", Slug("/api-v1"))
	}
	out, err := renderCase(t, []model.Pool{pool("a", model.RoundRobin, "container:web-1:3000"), pool("b", model.RoundRobin, "container:web-2:3000")},
		[]model.Route{route("app.example.com", "/api/v1", "a"), route("app.example.com", "/api-v1", "b")})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range out.Files {
		if strings.Contains(f.Path, "/locations/app.example.com/") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("both path routes get a location file, got %d", n)
	}
}

func TestDuplicateFilePathIsAnError(t *testing.T) {
	r := &renderer{}
	r.out.Files = []File{{Path: "/x/a.conf", ID: "route:a"}}
	if err := r.add("/x/a.conf", "route:b", "location.conf.tmpl", nil); err == nil || !strings.Contains(err.Error(), "route:a") {
		t.Errorf("duplicate path: %v", err)
	}
}

// A wildcard host's location include must not match a sibling host's
// directory: nginx expands * in the directory part of the include.
func TestWildcardLocationDirIsGlobSafe(t *testing.T) {
	out, err := renderCase(t, []model.Pool{pool("a", model.RoundRobin, "container:web-1:3000"), pool("b", model.RoundRobin, "container:web-2:3000")},
		[]model.Route{route("*.example.com", "/v1", "a"), route("api.example.com", "/v1", "b")})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	var incl string
	for _, f := range out.Files {
		p := filepath.Join(root, f.Path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.Body), 0o644); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(f.Path, "/locations/_wildcard_") {
			incl = filepath.Join(root, filepath.Dir(f.Path), "*.conf")
		}
		if strings.Contains(f.Body, "locations/*.") {
			t.Errorf("%s includes a glob over host dirs:\n%s", f.Path, f.Body)
		}
	}
	if incl == "" {
		t.Fatal("no _wildcard_ location dir rendered")
	}
	ms, _ := filepath.Glob(incl)
	if len(ms) != 1 {
		t.Errorf("wildcard include matches %v", ms)
	}
	if !strings.HasPrefix(HostDir(`~^a\.b$`), "_regex_") {
		t.Errorf("regex host dir: %s", HostDir(`~^a\.b$`))
	}
}
