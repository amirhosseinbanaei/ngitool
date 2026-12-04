package model

import "testing"

func TestOverlappingRoot(t *testing.T) {
	st := &State{Instances: []Adopted{{ID: "ctr:a", HostRoot: "/srv/front/conf.d/ngitool"}}}
	for root, want := range map[string]bool{
		"/srv/front/conf.d/ngitool":      true,  // two containers mount the same conf.d
		"/srv/front/conf.d/ngitool/":     true,  // same, trailing slash
		"/srv/front/conf.d":              true,  // contains it
		"/srv/front/conf.d/ngitool/deep": true,  // inside it
		"/srv/front/conf.d/ngitool-2":    false, // a sibling with a common prefix
		"/srv/other/conf.d/ngitool":      false,
		"":                               false,
	} {
		if got := st.OverlappingRoot("ctr:b", root) != nil; got != want {
			t.Errorf("%q: overlap %v, want %v", root, got, want)
		}
	}
	if st.OverlappingRoot("ctr:a", "/srv/front/conf.d/ngitool") != nil {
		t.Error("an instance does not overlap itself")
	}
}
