package cli

import (
	"strings"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/discover"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

// The live badum pool: the same container by its name and by its compose
// service. Both resolve to badum-site:3000; the second is refused.
func TestSameContainerTwiceIsRefused(t *testing.T) {
	rep := &discover.Report{Containers: []discover.Container{
		{Name: "front", Running: true, Networks: []string{"edge"}},
		{Name: "badum-site", Project: "badum-site", Service: "app", Running: true, Networks: []string{"edge"}, Exposed: []int{3000}},
	}}
	in := &discover.Instance{ID: "ctr:front", Kind: discover.KindContainer, Container: "front", Networks: []string{"edge"}}
	st := &model.State{}
	p := model.Pool{Name: "badum"}
	if err := membersFromSpecs(st, rep, in, []string{"container:badum-site:3000"}, &p); err != nil {
		t.Fatal(err)
	}
	err := membersFromSpecs(st, rep, in, []string{"service:badum-site/app:3000"}, &p)
	if err == nil || !strings.Contains(err.Error(), "same container and port") {
		t.Fatalf("duplicate target accepted: %v %+v", err, p.Members)
	}
	// Another port of the same container is a different target.
	if err := membersFromSpecs(st, rep, in, []string{"service:badum-site/app:3001"}, &p); err != nil {
		t.Errorf("other port refused: %v", err)
	}
	dup := model.Pool{Members: []model.Member{{Kind: model.KindContainer, Ref: "badum-site", Host: "badum-site", Port: 3000},
		{Kind: model.KindService, Ref: "badum-site/app", Host: "badum-site", Port: 3000}}}
	if d := poolDuplicates(rep, dup); len(d) != 1 {
		t.Errorf("poolDuplicates: %v", d)
	}
}
