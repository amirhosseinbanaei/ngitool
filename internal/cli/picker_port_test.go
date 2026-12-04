package cli

import "testing"

// One EXPOSE'd port is offered, not used silently: the select always has
// "Another port…" so a wrong EXPOSE can be corrected in the wizard.
func TestPortOptionsAlwaysOfferAnotherPort(t *testing.T) {
	opts := portOptions([]int{3000})
	if len(opts) != 2 || opts[0].Value != "3000" || opts[1].Value != "other" {
		t.Fatalf("options: %+v", opts)
	}
}
