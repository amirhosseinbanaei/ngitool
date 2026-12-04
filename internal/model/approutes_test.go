package model

import (
	"reflect"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/compose"
)

// The live moslehifard shape: routes to container:kavan_studio, whose
// labels say client-moslehifard-site/web. They are the app's routes.
func TestRoutesToAppCountsContainerMembers(t *testing.T) {
	a := compose.App{Name: "client-moslehifard-site", Project: "client-moslehifard-site"}
	st := &State{
		Pools: []Pool{
			{Name: "m1", Members: []Member{{Kind: KindContainer, Ref: "kavan_studio", Port: 3000}}},
			{Name: "m2", Members: []Member{{Kind: KindService, Ref: "client-moslehifard-site/web", Port: 3000}}},
			{Name: "other", Members: []Member{{Kind: KindContainer, Ref: "telorima_agent", Port: 3000}}},
		},
		Routes: []Route{{ID: "moslehifard.telorima.com", Pool: "m1"}, {ID: "moslehifard.telorima.ir", Pool: "m2"}, {ID: "voice.example.com", Pool: "other"}},
	}
	owners := map[string]CtrOwner{"kavan_studio": {Project: "client-moslehifard-site", Service: "web"}, "telorima_agent": {Project: "voice", Service: "agent"}}
	if got := st.RoutesToAppVia(a, "", owners); !reflect.DeepEqual(got, []string{"moslehifard.telorima.com", "moslehifard.telorima.ir"}) {
		t.Errorf("via containers: %v", got)
	}
	if got := st.RoutesToAppVia(a, "db", owners); got != nil {
		t.Errorf("another service: %v", got)
	}
	if got := st.RoutesToAppVia(a, "", nil); !reflect.DeepEqual(got, st.RoutesToApp(a, "")) {
		t.Errorf("nil owners is RoutesToApp: %v", got)
	}
}
