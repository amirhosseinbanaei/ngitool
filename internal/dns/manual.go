package dns

import (
	"context"

	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

// Manual is DNS without an API: nothing is automatic. Records come back
// as ByHand errors the CLI prints as the exact record to create. Zones
// are never found by asking it; `ngitool domain add <zone> --account`
// says a zone belongs to it. Its zones keep per-host HTTP-01 certificates
// (no wildcard without DNS-01).
type Manual struct{}

// ManualTTL is the TTL the printed records suggest.
const ManualTTL = 300

func init() {
	Register(Kind{
		Name: "manual", Label: "Manual (no API)",
		Scopes: "none — every record is printed for you to create at your DNS host",
		New:    func(Secret) Provider { return Manual{} },
	})
}

func (Manual) Kind() string                                          { return "manual" }
func (Manual) Caps() Caps                                            { return Caps{} }
func (Manual) Verify(context.Context) error                          { return nil }
func (Manual) Zones(context.Context) ([]model.Zone, error)           { return nil, nil }
func (Manual) FindZone(context.Context, string) (*model.Zone, error) { return nil, nil }
func (Manual) Records(context.Context, model.Zone, string) ([]Record, error) {
	return nil, nil
}

func (Manual) UpsertA(_ context.Context, _ model.Zone, name, ip string, _ bool) (string, error) {
	return "", &ByHand{Records: []ManualRecord{{Action: "create", Type: "A", Name: name, Value: ip, TTL: ManualTTL}}}
}

func (Manual) DeleteRecords(_ context.Context, _ model.Zone, name string) (int, error) {
	return 0, &ByHand{Records: []ManualRecord{{Action: "delete", Type: "A", Name: name, Value: "(any)", TTL: ManualTTL}}}
}

func (Manual) SetTXT(_ context.Context, _ model.Zone, name, value string) error {
	return &ByHand{Records: []ManualRecord{{Action: "create", Type: "TXT", Name: name, Value: value, TTL: 60}}}
}

func (Manual) DeleteTXT(_ context.Context, _ model.Zone, name, value string) error {
	return &ByHand{Records: []ManualRecord{{Action: "delete", Type: "TXT", Name: name, Value: value, TTL: 60}}}
}
