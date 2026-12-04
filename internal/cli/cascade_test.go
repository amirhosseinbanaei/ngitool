package cli

import (
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

// The cascade is planned from state read before the lock; when another run
// attached a route to the pool meanwhile, the pool must stay.
func TestCascadeKeepsAPoolAnotherRouteUsesMeanwhile(t *testing.T) {
	before := &model.State{Pools: []model.Pool{{Name: "p"}},
		Routes: []model.Route{{ID: "a.example.com", Pool: "p"}}}
	plan := cascadePlan(before, []string{"a.example.com"}, false)
	if len(plan.pools) != 1 {
		t.Fatalf("pool p is unused after the removal: %+v", plan)
	}
	fresh := before.Clone()
	fresh.Routes = append(fresh.Routes, model.Route{ID: "b.example.com", Pool: "p"})
	plan.apply(fresh)
	if fresh.Pool("p") == nil {
		t.Error("pool p is used by b.example.com in the fresh state and must stay")
	}
	if fresh.Route("a.example.com") != nil {
		t.Error("the route itself is removed")
	}
	alone := before.Clone()
	plan.apply(alone)
	if alone.Pool("p") != nil {
		t.Error("an unused pool goes")
	}
}
