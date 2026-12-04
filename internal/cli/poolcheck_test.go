package cli

import "testing"

func TestPoolCheckJoinsTheInstanceNamespace(t *testing.T) {
	if got := memberCheckNetwork("edge-nginx-1"); got != "container:edge-nginx-1" {
		t.Errorf("curl must share the instance's network namespace: %q", got)
	}
}
