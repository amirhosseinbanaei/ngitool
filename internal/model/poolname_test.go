package model

import (
	"strings"
	"testing"
)

func TestPoolNameStaysWithinTheLimit(t *testing.T) {
	st := &State{}
	host, path := "customer-portal-staging.internal-tools.example.com", "/api"
	n := st.PoolName(host, path)
	if err := ValidPoolName(n); err != nil {
		t.Fatalf("%s (%d chars): %v", n, len(n), err)
	}
	if n != st.PoolName(host, path) {
		t.Error("the name must be stable")
	}
	st.Pools = append(st.Pools, Pool{Name: n})
	n2 := st.PoolName(host, path)
	if n2 == n || ValidPoolName(n2) != nil {
		t.Errorf("second pool: %s (%v)", n2, ValidPoolName(n2))
	}
	if other := (&State{}).PoolName(host, "/apx"); other == n {
		t.Error("two long names that share their first 39 characters must differ")
	}
	if got := (&State{}).PoolName("api.example.com", "/v1"); got != "api_example_com_v1" {
		t.Errorf("short names are unchanged: %s", got)
	}
}

func TestPoolsWithTheSameUpstreamName(t *testing.T) {
	rep := scan()
	st := &State{Pools: []Pool{{Name: "shop-web", Instance: "ctr:front", Method: RoundRobin, Scheme: "http"},
		{Name: "shop_web", Instance: "ctr:front", Method: RoundRobin, Scheme: "http"}}}
	ps := CheckPool(st, rep, &st.Pools[1])
	found := false
	for _, p := range ps {
		if p.Code == "LB-13" && strings.Contains(p.Msg, "ngt_shop_web") {
			found = true
		}
	}
	if !found {
		t.Errorf("shop-web and shop_web share ngt_shop_web: %s", codes(ps))
	}
	if got := (&State{Pools: st.Pools[:1]}).PoolName("shop.web", ""); got == "shop_web" {
		t.Error("PoolName must not pick a name whose upstream is taken")
	}
}
