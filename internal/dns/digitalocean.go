package dns

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

// DigitalOcean is api.digitalocean.com/v2/domains: records and DNS-01,
// no proxy, no Origin CA. A zone's ID is its name.
type DigitalOcean struct{ a *api }

const digitalOceanAPI = "https://api.digitalocean.com/v2"

func init() {
	Register(Kind{
		Name: "digitalocean", Label: "DigitalOcean",
		Caps:    Caps{Records: true, DNS01: true},
		Secrets: []Field{{Key: "token", Label: "DigitalOcean personal access token"}},
		Scopes:  "a personal access token with Write scope (custom scopes: domain read + update, account read)",
		New: func(s Secret) Provider {
			return &DigitalOcean{a: newAPI("DigitalOcean", BaseURL("NGITOOL_DNS_DIGITALOCEAN_URL", digitalOceanAPI), s.Token, doError)}
		},
	})
}

func doError(b []byte) string {
	var e struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(b, &e)
	return e.Message
}

type doRecord struct {
	ID   int    `json:"id,omitempty"`
	Type string `json:"type"`
	Name string `json:"name"`
	Data string `json:"data"`
	TTL  int    `json:"ttl,omitempty"`
}

func (p *DigitalOcean) Kind() string { return "digitalocean" }
func (p *DigitalOcean) Caps() Caps   { return Caps{Records: true, DNS01: true} }

func (p *DigitalOcean) Verify(ctx context.Context) error {
	var r struct {
		Account struct {
			Status string `json:"status"`
		} `json:"account"`
	}
	if err := p.a.do(ctx, http.MethodGet, "/account", nil, &r); err != nil {
		return err
	}
	if r.Account.Status != "" && r.Account.Status != "active" {
		return &Error{Provider: "DigitalOcean", Msg: "the account is " + r.Account.Status}
	}
	return nil
}

func (p *DigitalOcean) Zones(ctx context.Context) ([]model.Zone, error) {
	var out []model.Zone
	for page := 1; page <= 50; page++ {
		var r struct {
			Domains []struct {
				Name string `json:"name"`
			} `json:"domains"`
			Links struct {
				Pages struct {
					Next string `json:"next"`
				} `json:"pages"`
			} `json:"links"`
		}
		if err := p.a.do(ctx, http.MethodGet, "/domains?per_page=200&page="+strconv.Itoa(page), nil, &r); err != nil {
			return nil, err
		}
		for _, d := range r.Domains {
			out = append(out, model.Zone{ID: d.Name, Name: d.Name})
		}
		if r.Links.Pages.Next == "" {
			break
		}
	}
	return out, nil
}

func (p *DigitalOcean) FindZone(ctx context.Context, host string) (*model.Zone, error) {
	for _, name := range Suffixes(host) {
		var r struct {
			Domain struct {
				Name string `json:"name"`
			} `json:"domain"`
		}
		err := p.a.do(ctx, http.MethodGet, "/domains/"+url.PathEscape(name), nil, &r)
		if isNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return &model.Zone{ID: firstOf(r.Domain.Name, name), Name: firstOf(r.Domain.Name, name)}, nil
	}
	return nil, nil
}

func (p *DigitalOcean) list(ctx context.Context, zone model.Zone, name, typ string) ([]doRecord, error) {
	q := url.Values{"name": {name}, "per_page": {"200"}}
	if typ != "" {
		q.Set("type", typ)
	}
	var r struct {
		Records []doRecord `json:"domain_records"`
	}
	if err := p.a.do(ctx, http.MethodGet, "/domains/"+url.PathEscape(zone.Name)+"/records?"+q.Encode(), nil, &r); err != nil {
		return nil, err
	}
	var out []doRecord
	for _, rec := range r.Records {
		// The name filter takes the full name; answers carry the relative one.
		if Absolute(rec.Name, zone.Name) == name && (typ == "" || rec.Type == typ) {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (p *DigitalOcean) Records(ctx context.Context, zone model.Zone, name string) ([]Record, error) {
	all, err := p.list(ctx, zone, name, "")
	if err != nil {
		return nil, err
	}
	var out []Record
	for _, r := range all {
		if r.Type == "A" || r.Type == "AAAA" || r.Type == "CNAME" {
			out = append(out, Record{ID: strconv.Itoa(r.ID), Type: r.Type, Name: name, Content: r.Data, TTL: r.TTL})
		}
	}
	return out, nil
}

func (p *DigitalOcean) UpsertA(ctx context.Context, zone model.Zone, name, ip string, _ bool) (string, error) {
	rs, err := p.Records(ctx, zone, name)
	if err != nil {
		return "", err
	}
	var as []Record
	for _, r := range rs {
		switch r.Type {
		case "CNAME":
			return "", &Error{Provider: "DigitalOcean", Msg: name + " is a CNAME to " + r.Content + " — change it in the control panel"}
		case "A":
			as = append(as, r)
		}
	}
	base := "/domains/" + url.PathEscape(zone.Name) + "/records"
	if len(as) == 0 {
		return Created, p.a.do(ctx, http.MethodPost, base, doRecord{Type: "A", Name: Relative(name, zone.Name), Data: ip, TTL: 300}, nil)
	}
	// Keep the record that already holds ip (else the first) and delete
	// every other A record, so no stale address keeps part of the traffic.
	keep := 0
	for i, r := range as {
		if r.Content == ip {
			keep = i
			break
		}
	}
	changed := false
	if as[keep].Content != ip {
		if err := p.a.do(ctx, http.MethodPut, base+"/"+as[keep].ID, doRecord{Type: "A", Name: Relative(name, zone.Name), Data: ip}, nil); err != nil {
			return "", err
		}
		changed = true
	}
	for i, r := range as {
		if i == keep {
			continue
		}
		if err := p.a.do(ctx, http.MethodDelete, base+"/"+r.ID, nil, nil); err != nil {
			return "", err
		}
		changed = true
	}
	if !changed {
		return Unchanged, nil
	}
	return Updated, nil
}

func (p *DigitalOcean) DeleteRecords(ctx context.Context, zone model.Zone, name string) (int, error) {
	rs, err := p.Records(ctx, zone, name)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rs {
		if r.Type != "A" && r.Type != "AAAA" {
			continue
		}
		if err := p.a.do(ctx, http.MethodDelete, "/domains/"+url.PathEscape(zone.Name)+"/records/"+r.ID, nil, nil); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (p *DigitalOcean) SetTXT(ctx context.Context, zone model.Zone, name, value string) error {
	rs, err := p.list(ctx, zone, name, "TXT")
	if err != nil {
		return err
	}
	for _, r := range rs {
		if strings.Trim(r.Data, `"`) == value {
			return nil
		}
	}
	return p.a.do(ctx, http.MethodPost, "/domains/"+url.PathEscape(zone.Name)+"/records", doRecord{Type: "TXT", Name: Relative(name, zone.Name), Data: value, TTL: 60}, nil)
}

func (p *DigitalOcean) DeleteTXT(ctx context.Context, zone model.Zone, name, value string) error {
	rs, err := p.list(ctx, zone, name, "TXT")
	if err != nil {
		return err
	}
	for _, r := range rs {
		if strings.Trim(r.Data, `"`) == value {
			if err := p.a.do(ctx, http.MethodDelete, "/domains/"+url.PathEscape(zone.Name)+"/records/"+strconv.Itoa(r.ID), nil, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func firstOf(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}
