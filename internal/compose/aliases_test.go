package compose

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Judged by network and alias alone: other compose files are a note;
// off the network, or without the alias, it is detached.
func TestDriftJudgesByNetworkAndAlias(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "compose.yaml")
	touch(t, base)
	a := App{Name: "shop", Project: "shop", WorkingDir: dir, Files: []string{base},
		Attached: map[string]Attach{"web": {Network: "edge", Alias: "shop-web", Keys: []string{"default"}, Manual: true}}}
	ctr := func(aliases map[string][]string, nets ...string) []Ctr {
		return []Ctr{{Name: "shop-web-1", Running: true, Project: "shop", Service: "web",
			ConfigFiles: []string{base, "/tmp/x/ngitool-edge.override.yaml"}, Networks: nets, Aliases: aliases}}
	}
	if d := Check(a, ctr(map[string][]string{"edge": {"shop-web", "web"}}, "shop_default", "edge")); d.Status != NetOK || d.Note != OtherFilesNote {
		t.Errorf("on network with alias: %+v", d)
	}
	if d := Check(a, ctr(map[string][]string{"edge": {"web"}}, "shop_default", "edge")); d.Status != NetDetached || d.Note != "" {
		t.Errorf("without the alias: %+v", d)
	}
	if d := Check(a, ctr(nil, "shop_default", "edge")); d.Status != NetOK {
		t.Errorf("aliases unknown: judged by the network alone: %+v", d)
	}
	if d := Check(a, ctr(nil, "shop_default")); d.Status != NetDetached {
		t.Errorf("off the network: %+v", d)
	}
}

func TestParseAliases(t *testing.T) {
	out := "/shop-web-1\t{\"edge\":{\"Aliases\":[\"shop-web\"],\"DNSNames\":[\"shop-web\",\"shop-web-1\",\"abc123\"]},\"shop_default\":{\"Aliases\":null,\"DNSNames\":null}}\n"
	got := ParseAliases(out)
	want := map[string]map[string][]string{"shop-web-1": {"edge": {"shop-web", "shop-web-1", "abc123"}, "shop_default": {}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	if len(ParseAliases("garbage\n")) != 0 || !strings.Contains(aliasFormat, "NetworkSettings.Networks") {
		t.Error("garbage")
	}
}
