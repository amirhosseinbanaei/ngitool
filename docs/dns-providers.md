# DNS providers and zone certificates

NgiTool keeps DNS records and issues certificates through **named DNS
accounts**. An account is one provider kind plus one token: any number of
them, of any kind, side by side (two or three Cloudflare accounts is the
normal case). Each zone NgiTool knows (`ngitool domain ls`) records which
account owns it, and which **zone certificates** it has.

```
ngitool dns providers                         # the kinds and what each can do
ngitool dns account add --kind cloudflare --name cf-main --token-file ~/cf.token
ngitool dns account ls | show <name> | verify [name] | edit <name> | rm <name>
ngitool dns zones [--account NAME]            # the zones every account can see
ngitool domain add example.com [--account A] [--issue origin|public|none]
ngitool cert consolidate [--zone Z] [--dry-run] [--remove-old]
```

## Kinds

| Kind | API | Records | Proxy | Origin CA | DNS-01 | Token |
|---|---|---|---|---|---|---|
| `cloudflare` | api.cloudflare.com/client/v4 | ✔ | ✔ | ✔ | ✔ (certbot-dns-cloudflare) | API token |
| `digitalocean` | api.digitalocean.com/v2 (domains) | ✔ | – | – | ✔ (NgiTool's certbot hook) | personal access token |
| `hetzner` | api.hetzner.cloud/v1 (zones, rrsets) | ✔ | – | – | ✔ (NgiTool's certbot hook) | Hetzner Cloud project API token |
| `manual` | none | printed for you | – | – | – | none |

### Cloudflare

Create an API token (My Profile → API Tokens → Create Token → custom) with:

- **Zone → Zone → Read** — find which zone a host is in, list zones;
- **Zone → DNS → Edit** — A records (route add's DNS step, removal) and
  DNS-01 TXT records;
- **Zone → SSL and Certificates → Edit** — Cloudflare Origin CA certificates.

Zone Resources: the zones the account should manage. `ngitool dns account
verify` and `ngitool doctor` say which of these a token lacks (Origin CA is
checked by listing the zone's origin certificates; creating one cannot be
checked without creating one).

**DNS-01:** certbot's Cloudflare plugin, with a per-account credentials
file NgiTool writes into the edge stack just before issuance:
`<stack>/secrets/dns/<account>.ini` (0600 in a 0700 directory). An edge
stack's own `secrets/cloudflare.ini` keeps working for certificates whose
renewal configs name `/secrets/cloudflare.ini`.

### DigitalOcean

A personal access token with **Write** scope (or, with custom scopes:
`domain` read + update and `account` read). Zones are the domains under
Networking → Domains.

**DNS-01:** certbot runs `--manual --preferred-challenges dns` with
`--manual-auth-hook "/usr/local/bin/ngitool dns acme-hook auth --account
<name>"` and the matching `cleanup` hook. The hook runs inside the edge
stack's certbot container (the static ngitool binary is mounted read-only
at `/usr/local/bin/ngitool`), reads `CERTBOT_DOMAIN` and
`CERTBOT_VALIDATION`, adds the `_acme-challenge` TXT value through the API
(the apex and its wildcard are validated with two values at once), and then
waits until **every authoritative name server** of the zone answers with it
— no fixed sleep. Its token is `<stack>/secrets/dns/<account>.json`
(0600). certbot stores the hook command in the renewal config, so the
container's 12-hour renew loop renews with it again.

### Hetzner

The `hetzner` kind uses DNS in the **Hetzner Cloud API**
(`api.hetzner.cloud/v1`, zones and rrsets), which Hetzner documents as the
current API for DNS. Create a project API token with **Read & Write** in
Hetzner Console, in the project that holds the zones. Tokens of the old DNS
Console (`dns.hetzner.com/api/v1`, `Auth-API-Token`) do not work with it;
when Hetzner refuses a token, NgiTool says so. TXT values are written
quoted, as the Cloud API requires. DNS-01 works like DigitalOcean's.

### Manual

For DNS hosted somewhere without an API (a registrar's panel). Nothing is
automatic: `ngitool domain add example.org --account <manual-account>`
says the zone belongs to it, route add's DNS step prints the exact record
to create (type, name, value, TTL), and removal prints what to delete. A
zone without a DNS API cannot get a wildcard certificate (that needs
DNS-01), so its hosts keep getting **per-host Let's Encrypt HTTP-01
certificates**, exactly as before.

## Secrets

- An account's token lives in `/etc/ngitool/dns/<name>.json` (0600, the
  directory 0700), or — for an edge stack's token adopted as an account —
  in that stack's `secrets/cloudflare.ini`, where it already was. Never in
  `state.json`, never printed, never in `--json` output.
- `--token-file FILE` (or `$CLOUDFLARE_API_TOKEN` for a Cloudflare
  account) off a terminal; a masked input on one. Every token is verified
  with its provider before it is kept.
- `ngitool dns account edit <name> --token-file F` rotates the token and
  rewrites every copy in edge stacks. Renaming an account whose token has
  certbot copies is refused without `--force`: renewal configs name the
  file.
- `$CLOUDFLARE_API_TOKEN` keeps working as an implicit, unsaved Cloudflare
  account.

## Which account owns a zone

1. the domain record (`domain add`, `domain edit`, or cached);
2. otherwise every account with an API is asked (`FindZone`, longest
   suffix first, so a delegated `sub.example.com` zone wins over
   `example.com`); a single saved hit is cached in `state.json`;
3. two accounts that both see the zone: asked on a terminal, `--account
   NAME` off one (CERT-09).

After an upgrade from schema 4, an edge stack whose `secrets/cloudflare.ini`
holds a token is offered as a Cloudflare account named `cloudflare` (then
`cloudflare-2` …) the first time an account is needed — adopted in place
with `--yes`, used for that run only otherwise (EDGE-06).

## Zone certificates

One certificate serves every host of a zone: the apex and `*.zone`.

- `route add app.example.com` uses the zone's certificate when it covers the
  host — no issuance, no question, one line naming it.
- No zone certificate yet: a proxied Cloudflare host gets a **Cloudflare
  Origin CA** certificate for `example.com, *.example.com`; a DNS-only host
  or a zone at another provider gets a **Let's Encrypt** one through DNS-01
  with the zone's account (the edge stack's certbot). A manual zone (or no
  account) falls back to the per-host HTTP-01 path.
- A host two levels down (`x.y.example.com`): `*.example.com` does not cover
  it. The zone certificate is issued again under the same name with
  `*.y.example.com` added (Origin CA: a new certificate; Let's Encrypt:
  `certbot --expand`), and every route using it is updated in the same
  apply.
- `--cert NAME` and `--issue KIND` on route add still win.
- `ngitool cert consolidate` moves existing routes of a zone onto its zone
  certificate (one apply per instance) and lists the per-host certificates
  that are unused afterwards; `--remove-old` deletes those (never one a route
  still names); `--dry-run` prints the plan and changes nothing.

## Adding a provider kind

1. A new file `internal/dns/<kind>.go` with a type implementing
   `dns.Provider` (Kind, Caps, Verify, Zones, FindZone, Records, UpsertA,
   DeleteRecords, SetTXT, DeleteTXT). Use `newAPI` from `http.go` for a
   JSON API with a bearer token, and `dns.BaseURL("NGITOOL_DNS_<KIND>_URL",
   default)` for the endpoint. Only `net/http` and `encoding/json`: no
   provider SDKs. UpsertA refuses to replace a CNAME; SetTXT adds a value
   and keeps the others.
2. One `init()` calling `dns.Register(dns.Kind{Name, Label, Caps, Secrets,
   Scopes, New})`.
3. Unit tests against an `httptest.Server` (see `fake_test.go`); never a
   real API.
4. DNS-01 needs nothing else: kinds other than `cloudflare` go through
   `ngitool dns acme-hook`.

`NGITOOL_DNS_CLOUDFLARE_URL`, `NGITOOL_DNS_DIGITALOCEAN_URL` and
`NGITOOL_DNS_HETZNER_URL` point a driver at another base URL. They exist for
tests and verification runs against fake servers only.
