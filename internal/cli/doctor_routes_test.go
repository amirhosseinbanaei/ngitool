package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/discover"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// The live asansabt shape: a service member stored as the bare name "web",
// which five other containers on the shared network also answer to. No
// change touched that pool, so nothing reported it — doctor now does.
func TestDoctorRoutesFindsSharedNamesAndDuplicates(t *testing.T) {
	e, _, _, _ := routeWorld(t)
	e.fixed.Containers = append(e.fixed.Containers,
		discover.Container{Name: "Asansabt-Website", Project: "asansabt-website", Service: "web", Running: true, Networks: []string{"app"}, DNS: map[string][]string{"app": {"web", "Asansabt-Website"}}},
		discover.Container{Name: "kavan_studio", Project: "client-moslehifard-site", Service: "web", Running: true, Networks: []string{"app"}, DNS: map[string][]string{"app": {"web", "kavan_studio"}}})
	st := &model.State{
		Instances: []model.Adopted{{ID: "ctr:front", Kind: "container", Layout: "mount", Root: "/etc/nginx/conf.d"}},
		Pools: []model.Pool{
			{Name: "asansabt", Instance: "ctr:front", Method: "round_robin", Scheme: "http",
				Members: []model.Member{{Kind: model.KindService, Ref: "asansabt-website/web", Host: "web", Port: 3005}}},
			{Name: "twice", Instance: "ctr:front", Method: "round_robin", Scheme: "http",
				Members: []model.Member{{Kind: model.KindContainer, Ref: "web-1", Host: "web-1", Port: 3000}, {Kind: model.KindContainer, Ref: "web-1", Host: "web-1", Port: 3000, Weight: 2}}},
		},
		Routes: []model.Route{{ID: "asansabt.example.com", Instance: "ctr:front", Host: "asansabt.example.com", Pool: "asansabt", Enabled: true, HTTP: "serve"}},
	}
	if err := model.Save(e.paths, st); err != nil {
		t.Fatal(err)
	}
	r := checkRoutesPools(context.Background(), e)
	if r.Status != ui.StatusFail || !strings.Contains(r.Detail, "RP-25") || !strings.Contains(r.Detail, "the same target twice") {
		t.Fatalf("doctor routes: %+v", r)
	}
	if r.Fix == "" {
		t.Error("a failed check carries a fix")
	}
}

func TestDoctorRoutesOKWithoutRoutes(t *testing.T) {
	e, _, _, _ := routeWorld(t)
	if r := checkRoutesPools(context.Background(), e); r.Status != ui.StatusOK {
		t.Errorf("empty state: %+v", r)
	}
}
