package certs

import (
	"strings"
	"testing"
)

func TestValidNameRefusesEscapesAndInjection(t *testing.T) {
	for _, ok := range []string{"example.com", "*.example.com", "api-2.example.com", "xn--mgbh0fb.xn--mgba3a4f16a", "media_old"} {
		if err := ValidName(ok); err != nil {
			t.Errorf("ValidName(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"", "../../etc", "../../../../etc", "a/../b", "a..b", "x;include /etc/shadow", "x\ninclude y", "Upper.com", "a b", "/abs", "a/b", ".hidden", strings.Repeat("a", 254)} {
		if err := ValidName(bad); err == nil {
			t.Errorf("ValidName(%q) = nil, want an error", bad)
		}
	}
}

func TestSafePathRefusesWhatNginxWouldSplit(t *testing.T) {
	if err := SafePath("/etc/edge-certs/example.com/fullchain.pem"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "/x/a b.pem", "/x/a;include /etc/shadow;#", "/x/a\n.pem", "/x/$var.pem", "/x/{a}.pem", "/x/'a'.pem"} {
		if err := SafePath(bad); err == nil {
			t.Errorf("SafePath(%q) = nil, want an error", bad)
		}
	}
}
