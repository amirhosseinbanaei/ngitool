package dns

import (
	"context"
	"errors"

	"github.com/amirhosseinbanaei/NgiTool/internal/cloudflare"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

// Cloudflare wraps internal/cloudflare's client; Origin CA stays there.
type Cloudflare struct{ C *cloudflare.Client }

func init() {
	Register(Kind{
		Name: "cloudflare", Label: "Cloudflare",
		Caps:    Caps{Records: true, Proxy: true, OriginCA: true, DNS01: true},
		Secrets: []Field{{Key: "token", Label: "Cloudflare API token"}},
		Scopes:  "Zone → DNS → Edit (records, DNS-01); Zone → SSL and Certificates → Edit (Origin CA); Zone → Zone → Read",
		New: func(s Secret) Provider {
			c := cloudflare.New(s.Token)
			c.Base = BaseURL("NGITOOL_DNS_CLOUDFLARE_URL", cloudflare.APIBase)
			return &Cloudflare{C: c}
		},
	})
}

func (p *Cloudflare) Kind() string { return "cloudflare" }
func (p *Cloudflare) Caps() Caps {
	return Caps{Records: true, Proxy: true, OriginCA: true, DNS01: true}
}
func (p *Cloudflare) Verify(ctx context.Context) error { return p.C.Verify(ctx) }

func (p *Cloudflare) Zones(ctx context.Context) ([]model.Zone, error) {
	zs, err := p.C.Zones(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.Zone, 0, len(zs))
	for _, z := range zs {
		out = append(out, model.Zone{ID: z.ID, Name: z.Name})
	}
	return out, nil
}

func (p *Cloudflare) FindZone(ctx context.Context, host string) (*model.Zone, error) {
	z, err := p.C.FindZone(ctx, host)
	if err != nil || z == nil {
		return nil, err
	}
	return &model.Zone{ID: z.ID, Name: z.Name}, nil
}

func (p *Cloudflare) Records(ctx context.Context, zone model.Zone, name string) ([]Record, error) {
	rs, err := p.C.Records(ctx, zone.ID, name)
	if err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(rs))
	for _, r := range rs {
		out = append(out, Record{ID: r.ID, Type: r.Type, Name: r.Name, Content: r.Content, Proxied: r.Proxied, TTL: r.TTL})
	}
	return out, nil
}

func (p *Cloudflare) UpsertA(ctx context.Context, zone model.Zone, name, ip string, proxied bool) (string, error) {
	return p.C.UpsertA(ctx, zone.ID, name, ip, proxied)
}

func (p *Cloudflare) DeleteRecords(ctx context.Context, zone model.Zone, name string) (int, error) {
	return p.C.DeleteRecords(ctx, zone.ID, name)
}

func (p *Cloudflare) SetTXT(ctx context.Context, zone model.Zone, name, value string) error {
	return p.C.AddTXT(ctx, zone.ID, name, value)
}

func (p *Cloudflare) DeleteTXT(ctx context.Context, zone model.Zone, name, value string) error {
	return p.C.DeleteTXT(ctx, zone.ID, name, value)
}

// MissingScopes checks what can be checked without changing anything:
// the token sees zones, and can list Origin CA certificates.
func (p *Cloudflare) MissingScopes(ctx context.Context) []string {
	zs, err := p.C.Zones(ctx)
	if err != nil {
		return []string{"Zone → Zone → Read (" + err.Error() + ")"}
	}
	if len(zs) == 0 {
		return []string{"no zone is visible to this token (Zone Resources: include the zones)"}
	}
	if err := p.C.CheckOriginCA(ctx, zs[0].ID); err != nil {
		var ce *cloudflare.Error
		if errors.As(err, &ce) {
			return []string{"Zone → SSL and Certificates → Edit: Origin CA certificates cannot be made (" + ce.Msg + ")"}
		}
		return []string{"Origin CA: " + err.Error()}
	}
	return nil
}
