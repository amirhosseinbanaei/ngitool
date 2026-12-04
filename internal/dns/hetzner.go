package dns

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

// Hetzner is DNS in the Hetzner Cloud API (api.hetzner.cloud/v1: zones
// and rrsets), the API Hetzner documents as current. Tokens of the old DNS
// Console (dns.hetzner.com/api/v1) do not work with it; a rejected token
// gets that hint. Records and DNS-01.
type Hetzner struct{ a *api }

const hetznerAPI = "https://api.hetzner.cloud/v1"

func init() {
	Register(Kind{
		Name: "hetzner", Label: "Hetzner (Cloud API)",
		Caps:    Caps{Records: true, DNS01: true},
		Secrets: []Field{{Key: "token", Label: "Hetzner Cloud API token (Read & Write)"}},
		Scopes:  "a project API token with Read & Write, created in Hetzner Console for the project holding the zones (old DNS Console tokens do not work)",
		New: func(s Secret) Provider {
			return &Hetzner{a: newAPI("Hetzner", BaseURL("NGITOOL_DNS_HETZNER_URL", hetznerAPI), s.Token, hzError)}
		},
	})
}

func hzError(b []byte) string {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(b, &e)
	return e.Error.Message
}

type hzZone struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type hzValue struct {
	Value   string `json:"value"`
	Comment string `json:"comment,omitempty"`
}

type hzRRSet struct {
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	TTL     *int      `json:"ttl,omitempty"`
	Records []hzValue `json:"records"`
}

// Changes to records are actions in the Cloud API: the answer carries an
// action that may still be running, and a zone whose action is running
// answers 423 "locked" to the next change. change waits for its action
// and retries a locked zone, so back-to-back changes (DNS-01's apex and
// wildcard, a host and its www) never race.
type hzAction struct {
	ID     int64  `json:"id"`
	Status string `json:"status"` // running, success, error
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// hzSleep is time.Sleep; tests replace it.
var hzSleep = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

const (
	hzWait    = 60 * time.Second       // longest wait for one action
	hzPoll    = 500 * time.Millisecond // between action polls and locked retries
	hzRetries = 20                     // locked answers before giving up
)

func (p *Hetzner) change(ctx context.Context, method, route string, body any) error {
	var r struct {
		Action *hzAction `json:"action"`
	}
	var err error
	for try := 0; ; try++ {
		err = p.a.do(ctx, method, route, body, &r)
		var e *Error
		if err == nil || !errors.As(err, &e) || e.Status != http.StatusLocked || try >= hzRetries {
			break
		}
		if serr := hzSleep(ctx, hzPoll); serr != nil {
			return serr
		}
	}
	if err != nil || r.Action == nil || r.Action.ID == 0 {
		return err
	}
	return p.wait(ctx, *r.Action)
}

// wait polls an action until it is no longer running.
func (p *Hetzner) wait(ctx context.Context, a hzAction) error {
	deadline := time.Now().Add(hzWait)
	for a.Status == "running" {
		if time.Now().After(deadline) {
			return &Error{Provider: "Hetzner", Msg: "action " + strconv.FormatInt(a.ID, 10) + " still running after " + hzWait.String()}
		}
		if err := hzSleep(ctx, hzPoll); err != nil {
			return err
		}
		var r struct {
			Action hzAction `json:"action"`
		}
		if err := p.a.do(ctx, http.MethodGet, "/actions/"+strconv.FormatInt(a.ID, 10), nil, &r); err != nil {
			return err
		}
		a = r.Action
	}
	if a.Status == "error" {
		msg := "action failed"
		if a.Error != nil && a.Error.Message != "" {
			msg = a.Error.Message
		}
		return &Error{Provider: "Hetzner", Msg: msg}
	}
	return nil
}

func (p *Hetzner) Kind() string { return "hetzner" }
func (p *Hetzner) Caps() Caps   { return Caps{Records: true, DNS01: true} }

func (p *Hetzner) Verify(ctx context.Context) error {
	return p.a.do(ctx, http.MethodGet, "/zones?per_page=1", nil, nil)
}

func (p *Hetzner) Zones(ctx context.Context) ([]model.Zone, error) {
	var out []model.Zone
	for page := 1; page <= 50; page++ {
		var r struct {
			Zones []hzZone `json:"zones"`
			Meta  struct {
				Pagination struct {
					NextPage *int `json:"next_page"`
				} `json:"pagination"`
			} `json:"meta"`
		}
		if err := p.a.do(ctx, http.MethodGet, "/zones?per_page=50&page="+strconv.Itoa(page), nil, &r); err != nil {
			return nil, err
		}
		for _, z := range r.Zones {
			out = append(out, model.Zone{ID: strconv.FormatInt(z.ID, 10), Name: z.Name})
		}
		if r.Meta.Pagination.NextPage == nil || len(r.Zones) == 0 {
			break
		}
	}
	return out, nil
}

func (p *Hetzner) FindZone(ctx context.Context, host string) (*model.Zone, error) {
	for _, name := range Suffixes(host) {
		var r struct {
			Zone hzZone `json:"zone"`
		}
		err := p.a.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(name), nil, &r)
		if isNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if r.Zone.Name == "" {
			continue
		}
		return &model.Zone{ID: strconv.FormatInt(r.Zone.ID, 10), Name: r.Zone.Name}, nil
	}
	return nil, nil
}

func (p *Hetzner) zonePath(zone model.Zone) string {
	return "/zones/" + url.PathEscape(firstOf(zone.ID, zone.Name))
}

// rrset is one rrset, nil when it does not exist.
func (p *Hetzner) rrset(ctx context.Context, zone model.Zone, rel, typ string) (*hzRRSet, error) {
	var r struct {
		RRSet hzRRSet `json:"rrset"`
	}
	err := p.a.do(ctx, http.MethodGet, p.zonePath(zone)+"/rrsets/"+url.PathEscape(rel)+"/"+typ, nil, &r)
	if isNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r.RRSet, nil
}

func (p *Hetzner) Records(ctx context.Context, zone model.Zone, name string) ([]Record, error) {
	rel := Relative(name, zone.Name)
	var out []Record
	for _, typ := range []string{"A", "AAAA", "CNAME"} {
		rs, err := p.rrset(ctx, zone, rel, typ)
		if err != nil {
			return nil, err
		}
		if rs == nil {
			continue
		}
		for _, v := range rs.Records {
			r := Record{ID: rel + "/" + typ, Type: typ, Name: name, Content: strings.TrimSuffix(v.Value, ".")}
			if rs.TTL != nil {
				r.TTL = *rs.TTL
			}
			out = append(out, r)
		}
	}
	return out, nil
}

func (p *Hetzner) UpsertA(ctx context.Context, zone model.Zone, name, ip string, _ bool) (string, error) {
	rs, err := p.Records(ctx, zone, name)
	if err != nil {
		return "", err
	}
	var as []Record
	for _, r := range rs {
		switch r.Type {
		case "CNAME":
			return "", &Error{Provider: "Hetzner", Msg: name + " is a CNAME to " + r.Content + " — change it in Hetzner Console"}
		case "A":
			as = append(as, r)
		}
	}
	rel := Relative(name, zone.Name)
	vals := []hzValue{{Value: ip, Comment: "managed by NgiTool"}}
	if len(as) == 0 {
		ttl := 300
		return Created, p.change(ctx, http.MethodPost, p.zonePath(zone)+"/rrsets", hzRRSet{Name: rel, Type: "A", TTL: &ttl, Records: vals})
	}
	if len(as) == 1 && as[0].Content == ip {
		return Unchanged, nil
	}
	return Updated, p.change(ctx, http.MethodPost, p.zonePath(zone)+"/rrsets/"+url.PathEscape(rel)+"/A/actions/set_records", map[string]any{"records": vals})
}

func (p *Hetzner) DeleteRecords(ctx context.Context, zone model.Zone, name string) (int, error) {
	rel := Relative(name, zone.Name)
	n := 0
	for _, typ := range []string{"A", "AAAA"} {
		rs, err := p.rrset(ctx, zone, rel, typ)
		if err != nil {
			return n, err
		}
		if rs == nil {
			continue
		}
		if err := p.change(ctx, http.MethodDelete, p.zonePath(zone)+"/rrsets/"+url.PathEscape(rel)+"/"+typ, nil); err != nil {
			return n, err
		}
		n += len(rs.Records)
	}
	return n, nil
}

// TXT values are quoted in the Cloud API ("The value has to be quoted").
func hzQuote(v string) string { return strconv.Quote(v) }

func (p *Hetzner) SetTXT(ctx context.Context, zone model.Zone, name, value string) error {
	rel := Relative(name, zone.Name)
	rs, err := p.rrset(ctx, zone, rel, "TXT")
	if err != nil {
		return err
	}
	v := hzValue{Value: hzQuote(value)}
	if rs == nil {
		ttl := 60
		return p.change(ctx, http.MethodPost, p.zonePath(zone)+"/rrsets", hzRRSet{Name: rel, Type: "TXT", TTL: &ttl, Records: []hzValue{v}})
	}
	for _, x := range rs.Records {
		if strings.Trim(x.Value, `"`) == value {
			return nil
		}
	}
	return p.change(ctx, http.MethodPost, p.zonePath(zone)+"/rrsets/"+url.PathEscape(rel)+"/TXT/actions/add_records", map[string]any{"records": []hzValue{v}})
}

func (p *Hetzner) DeleteTXT(ctx context.Context, zone model.Zone, name, value string) error {
	rel := Relative(name, zone.Name)
	rs, err := p.rrset(ctx, zone, rel, "TXT")
	if err != nil || rs == nil {
		return err
	}
	var keep, gone []hzValue
	for _, x := range rs.Records {
		if strings.Trim(x.Value, `"`) == value {
			gone = append(gone, hzValue{Value: x.Value})
		} else {
			keep = append(keep, x)
		}
	}
	switch {
	case len(gone) == 0:
		return nil
	case len(keep) == 0:
		return p.change(ctx, http.MethodDelete, p.zonePath(zone)+"/rrsets/"+url.PathEscape(rel)+"/TXT", nil)
	}
	return p.change(ctx, http.MethodPost, p.zonePath(zone)+"/rrsets/"+url.PathEscape(rel)+"/TXT/actions/remove_records", map[string]any{"records": gone})
}
