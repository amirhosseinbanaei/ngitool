# NgiTool

**One command to run every nginx on your server as a reverse proxy and load
balancer — with HTTPS, DNS and Docker Compose handled for you.**

[![Release](https://img.shields.io/github/v/release/amirhosseinbanaei/ngitool?include_prereleases&sort=semver)](https://github.com/amirhosseinbanaei/ngitool/releases)
![Go](https://img.shields.io/github/go-mod/go-version/amirhosseinbanaei/ngitool)
![Platform](https://img.shields.io/badge/platform-linux%20amd64%20%7C%20arm64%20%7C%20armv7-informational)

![The NgiTool dashboard: routes on the left, the selected route and its pool members on the right](docs/screenshots/ngitool-routes-140x40.png)

NgiTool (`ngitool`, or the short alias `ngt`) is a single static Go binary. It
finds every nginx on a Linux server — installed on the host, in plain Docker
containers, inside Docker Compose projects — and lets you route hostnames to
your apps without writing nginx config by hand. If the server has no nginx
yet, it sets up its own nginx + certbot stack in one command.

```bash
ngitool route add shop.example.com --to app:shop/web:3000
```

That one line writes the nginx config, puts the container on nginx's network,
issues (or reuses) a certificate, sets the DNS record, tests with `nginx -t`,
reloads, and checks that the site answers. If any step fails, everything is
rolled back.

## Highlights

- **Finds what you already run.** Host nginx (systemd or not, several
  masters), nginx in containers and Compose projects, openresty and angie.
  It only writes to an nginx you allow it to adopt.
- **Reverse proxy and load balancing.** Hosts and paths, pools with
  least-connections, round robin, IP or consistent hash, weights, backups,
  draining and blue/green switches, WebSockets, upload limits, timeouts.
- **Docker Compose apps.** Link a project where it lives; NgiTool adds a few
  marked lines to its compose file so a plain `docker compose up -d` keeps
  the app routed. Build, restart, rebuild and follow logs from one place.
- **HTTPS without the busywork.** Let's Encrypt (HTTP-01 or DNS-01, with a
  preflight that protects your rate limit), Cloudflare Origin CA, your own
  certificate, or self-signed. One shared certificate per zone
  (`example.com` + `*.example.com`) instead of one per subdomain.
- **DNS through your providers.** Named accounts for **Cloudflare**
  (records, orange-cloud proxy, Origin CA), **DigitalOcean**, **Hetzner**,
  and a **manual** mode that prints the records to create. Several accounts
  of the same provider side by side.
- **Safe by design.** Every change is a diff you confirm, a snapshot,
  `nginx -t`, a reload and a real request. Files NgiTool did not write are
  never rewritten. `ngitool rollback` restores any of the last 20 snapshots.
- **A live dashboard.** Run `ngitool` in a terminal for a full-screen view of
  routes, apps, pools, certificates, DNS and health, with every action one
  key away.
- **Scriptable.** Every question has a flag, every list has `--json`, and
  `--yes` confirms, so the same commands work in CI and Ansible.

## Contents

- [Install](#install)
- [Quickstart](#quickstart)
- [The dashboard](#the-dashboard)
- [Everyday tasks](#everyday-tasks)
- [HTTPS, Cloudflare and DNS providers](#https-cloudflare-and-dns-providers)
- [Docker Compose apps](#docker-compose-apps)
- [The edge stack](#the-edge-stack)
- [Load balancing](#load-balancing)
- [Command reference](#command-reference)
- [How changes are applied safely](#how-changes-are-applied-safely)
- [Files, configuration and environment](#files-configuration-and-environment)
- [Updates](#updates)
- [Troubleshooting](#troubleshooting)
- [Migrating from nginx-edge](#migrating-from-nginx-edge)
- [Contributing](#contributing)

## Install

**Requirements:** Linux on amd64, arm64 or armv7, run as root (NgiTool reads
every nginx on the server and writes to the ones you allow). Docker with
Compose v2 is needed for containers and the edge stack; a host-installed
nginx works without Docker.

```bash
curl -fsSL https://raw.githubusercontent.com/amirhosseinbanaei/ngitool/main/install.sh | sh
```

The script downloads the latest release for your CPU, checks its SHA-256, and
installs `/usr/local/bin/ngitool` plus the alias `ngt`. Then:

```bash
ngitool doctor     # what this server has: root, Docker, Compose v2, ports, configs
ngitool            # the dashboard (or the help, off a terminal)
```

| | |
|---|---|
| A specific version | `curl -fsSL …/install.sh \| NGITOOL_VERSION=v1.0.0-test.3 sh` |
| Another prefix | `curl -fsSL …/install.sh \| NGITOOL_PREFIX=$HOME/.local sh` |
| From source | `git clone https://github.com/amirhosseinbanaei/ngitool && cd ngitool && make build` (Go 1.27+) |
| Uninstall | `ngitool uninstall` (binary and alias), or `--purge` to also remove `/etc/ngitool`, `/var/lib/ngitool` and `/var/cache/ngitool`. Your nginx, its files and containers stay. |

## Quickstart

**1. Look around.** Nothing is changed by these:

```bash
ngitool scan        # every nginx, who owns ports 80/443, what NgiTool may do to each
ngitool doctor      # the server's readiness, with a fix for each problem
```

**2. Pick the nginx NgiTool manages.** Either adopt one you already run
(`ngitool instance adopt` — it shows the plan first and adds one `include`
line, nothing else), or create NgiTool's own stack:

```
$ ngitool edge init --email admin@example.com --start

  Edge stack  /opt/ngitool/edge
✔ Creating Docker network edge
✔ Wrote the stack (12 written, 0 already there, 0 kept as they are)
✔ Fetched Cloudflare IP ranges (22 ranges)

  Ready
    Directory    /opt/ngitool/edge
    Network      edge  172.30.0.0/24 · host apps listen on 172.30.0.1
    Public IP    203.0.113.10
    Ports        80, 443

✔ Starting nginx and certbot
✔ Testing the new config (nginx -t)
✔ Reloading edge-nginx-1
```

**3. Link your app** — any Compose project on the server, in place:

```bash
ngitool app link /srv/shop
```

**4. Route a hostname to it:**

```
$ ngitool route add shop.example.com --to app:shop/web:80 --issue letsencrypt

  Edit /srv/shop/compose.yaml  web joins edge as shop-web
    +    networks:  # ngitool: edge network
    +      default: {}  # ngitool
    +      ngt_edge:  # ngitool: edge network
    +        aliases: [shop-web]  # ngitool
    …
  Add route
    Route        shop.example.com
    Instance     edge-nginx-1  edge:/opt/ngitool/edge
    Target       shop/web:80  compose-service
    TLS          Let's Encrypt (HTTP-01) · port 80 redirects
…
✔ Testing the new config (nginx -t)
✔ Reloading edge-nginx-1
✔ https://shop.example.com/ → 200 (12ms)
```

**5. Check on it** any time:

```
$ ngitool route ls

  edge:/opt/ngitool/edge  edge layout · /etc/nginx/edge
  └─ shop.example.com  https · shop.example.com · port 80 redirect
     └─ ● /  → shop/web:80  200 · Oct 1 09:25
```

Leave out any flag and NgiTool asks for it (on a terminal). Off a terminal,
every question has a flag and `--yes` confirms.

## The dashboard

Run `ngitool` with no arguments in a terminal (or `ngitool tui`). One screen
shows everything NgiTool manages and keeps it fresh — state every 2 s,
containers every 5 s, route health from the last probes — without writing
anything while you watch.

| 80×24, teal | 80×24, violet | 40×12 |
|---|---|---|
| ![Apps in the teal theme](docs/screenshots/teal-80x24.png) | ![DNS accounts in the violet theme](docs/screenshots/violet-80x24.png) | ![The overview on a phone-sized screen](docs/screenshots/ngitool-40x12.png) |

| Section | Shows |
|---|---|
| 1 Overview | what needs attention (Enter jumps to it) and the counts at a glance |
| 2 Routes | every route with health, instance and target; members, TLS, DNS mode, the rendered file and its problems |
| 3 Apps | linked Compose projects: services, network status, NgiTool's lines in the compose file, routes |
| 4 Pools | members, method, health |
| 5 Certificates | zone and per-host certificates, issuer, days left, routes using each |
| 6 DNS | accounts by provider with their verify status, zones and routes |
| 7 Edge & instances | the edge stack, every nginx found, the front door |
| 8 Doctor | every doctor check, run again with `d` |

**Keys:** `1`–`8` sections · `↑↓`/`jk` move · `tab` focus · `enter` open ·
`a` add · `e` edit · `x` remove (asks first) · `u` up/enable/renew/verify ·
`b` rebuild · `l` logs · `r` reload · `c` check routes · `d` doctor ·
`t` theme · `y` copy · `/` command bar · `?` help · `q` quit.

Every action runs the CLI's own command with the terminal handed over — the
same wizard, diff and confirm you get on the command line — then comes back
and refreshes. Three themes (`ngitool`, `teal`, `violet`) in dark and light,
saved per user; `NO_COLOR=1` and `NGITOOL_REDUCED_MOTION=1` are honoured.
Without root the dashboard is read-only. The classic grouped menu is still
there as `ngitool menu`.

![The command bar over the Apps section](docs/screenshots/violet-140x40-commands.png)

## Everyday tasks

**Route to anything.** A target can be:

| Target | Meaning |
|---|---|
| `app:APP/SERVICE:PORT` | a service of a linked Compose app |
| `service:PROJECT/SERVICE:PORT` | a service of any running Compose project |
| `container:NAME:PORT` | a container by name |
| `port:PORT` | a process listening on the host |
| `HOST:PORT`, `https://HOST` | another server |
| `unix:/path.sock` | a Unix socket |
| `static:FOLDER` | a static folder (`www/FOLDER` in the edge stack, or `/dir` on host nginx) |

```bash
# A container, a host process, a static site
ngitool route add api.example.com --to container:api:3000
ngitool route add admin.example.com --to port:8081
ngitool route add docs.example.com --to static:docs

# A path of a host (keeps /blog by default; --strip sends /x instead of /blog/x)
ngitool route add example.com/blog --to service:blog/web:3000 --strip

# Apex + www and larger uploads (WebSockets pass through by default)
ngitool route add example.com --www --to app:site/web:3000 --body-size 500m

# Preview without writing anything
ngitool route add test.example.com --to port:9000 --dry-run
```

**Change or remove.**

```bash
ngitool route edit shop.example.com --body-size 100m
ngitool route disable shop.example.com      # keep it in state, take it out of nginx
ngitool rm shop.example.com                 # a host, with what only it used
ngitool rm --app shop                       # an app with its routes and compose lines
```

**Run your apps.**

```bash
ngitool app ls
ngitool app rebuild shop --no-cache         # also prunes the build cache it leaves behind
ngitool app logs shop
```

**Deploy without downtime.**

```bash
ngitool pool drain api api1                         # take one member out for a deploy
ngitool pool undrain api api1
ngitool pool switch api --to container:api-v2:80    # blue/green: the old set stays as backup…
ngitool pool switch api --confirm                   # …until you confirm (or --revert)
```

## HTTPS, Cloudflare and DNS providers

### Which certificate do I need?

It depends on who your visitors connect to:

```
DNS only (grey cloud, or a provider without a proxy)
  visitor ──HTTPS──► your nginx ──► app
  needs a certificate browsers trust: Let's Encrypt

Cloudflare proxied (orange cloud)
  visitor ──HTTPS──► Cloudflare ──HTTPS──► your nginx ──► app
  only Cloudflare connects to you: a Cloudflare Origin CA certificate is enough
```

| Your DNS record | Certificate | Cloudflare SSL/TLS mode |
|---|---|---|
| Cloudflare, proxied (orange) | Cloudflare Origin CA — 15 years, no renewal | **Full (strict)** |
| Cloudflare, DNS only (grey) | Let's Encrypt | — |
| DigitalOcean, Hetzner, your registrar… | Let's Encrypt | — |

- "Flexible" SSL mode in Cloudflare causes redirect loops; use Full (strict).
- Switching a record from orange to grey breaks a host on Origin CA, because
  browsers do not trust it. Give it a Let's Encrypt certificate first.
- Behind Cloudflare, nginx and your apps still see the visitor's real IP
  (`ngitool edge cf-sync` keeps Cloudflare's IP ranges current).

### When NgiTool has an API token for your DNS

Add the account once:

```bash
ngitool dns account add --kind cloudflare   --name cf-main --token-file ~/cf.token
ngitool dns account add --kind digitalocean --name do      --token-file ~/do.token
ngitool dns account add --kind hetzner      --name hz      --token-file ~/hz.token
ngitool dns zones                           # every zone every account can see
```

From then on **don't create records by hand** — `route add` does it:

```bash
# Cloudflare, orange cloud: the A record + an Origin CA certificate for example.com and *.example.com
ngitool route add app.example.com --to app:shop/web:3000 --dns proxied

# Any provider, no proxy: the A record + a Let's Encrypt certificate through DNS-01
ngitool route add app.example.com --to app:shop/web:3000 --dns dns-only
```

The first host of a zone gets a **zone certificate** (`example.com` +
`*.example.com`); every later subdomain reuses it without issuing anything.
A host two levels down (`x.y.example.com`) reissues it with
`*.y.example.com` and moves every route along in the same change.
`--dns skip` leaves the record alone; `--cert` and `--issue` still choose a
certificate by hand.

| Provider | `--kind` | Records | Proxy | Origin CA | DNS-01 (wildcards) | Token |
|---|---|:-:|:-:|:-:|:-:|---|
| Cloudflare | `cloudflare` | ✔ | ✔ | ✔ | ✔ | API token: Zone → DNS → Edit, Zone → SSL and Certificates → Edit, Zone → Zone → Read |
| DigitalOcean | `digitalocean` | ✔ | | | ✔ | personal access token with write scope |
| Hetzner | `hetzner` | ✔ | | | ✔ | Hetzner Cloud project token (Read & Write) — old DNS Console tokens do not work |
| Manual | `manual` | printed for you | | | | none |

Tokens are verified before they are kept, stored in
`/etc/ngitool/dns/<name>.json` (0600) and never printed. More detail, and how
to add a provider: [docs/dns-providers.md](docs/dns-providers.md).

### When NgiTool has no token for your DNS

Create the A record yourself (your server's IP), wait until it resolves, then:

```bash
ngitool route add app.example.com --to app:shop/web:3000 --issue letsencrypt --challenge http
```

Before asking Let's Encrypt, NgiTool fetches a test file from the name over
the internet, so a wrong record or a closed port 80 never spends your rate
limit. This also works behind Cloudflare's proxy. Or record the zone under a
`manual` account (`ngitool domain add example.com --account registrar`) and
NgiTool prints every record you need to create.

### Certificates by hand

```bash
ngitool cert add example.com --wildcard --kind letsencrypt --challenge dns
ngitool cert add example.com --wildcard --kind origin              # Cloudflare Origin CA
ngitool cert add shop.example.com --kind custom --cert-file fullchain.pem --key-file privkey.pem
ngitool cert ls                                                    # days left on each
ngitool cert consolidate --dry-run                                 # move per-host certificates onto zone ones
ngitool cert aop example.com on                                    # only Cloudflare may connect
```

Turn on Authenticated Origin Pulls in Cloudflare (SSL/TLS → Origin Server)
**before** `cert aop … on`, or every request fails with a 400. Let's Encrypt
certificates renew on their own (certbot, every 12 hours). Wildcards cover
one level: `*.example.com` does not cover `a.b.example.com`.

## Docker Compose apps

A linked app is a Compose project referenced where it lives — its own files,
in merge order, always run with explicit `-p`, `--project-directory` and
every `-f`. Apps don't publish ports: they join nginx's network, and routes
use a stable alias (`<app>-<service>`), never an IP.

To put a service on that network, NgiTool adds a few lines to the compose
file that defines it, each ending in `# ngitool`:

```yaml
services:
  web:
    networks:  # ngitool: edge network
      default: {}  # ngitool
      ngt_edge:  # ngitool: edge network
        aliases: [shop-web]  # ngitool
    image: shop-web:1
networks:  # ngitool: edge network
  ngt_edge:  # ngitool: edge network
    name: edge  # ngitool
    external: true  # ngitool
```

- Nothing else in the file changes: comments, order, quoting, indentation
  and line endings stay byte for byte.
- The diff is shown first, `docker compose config -q` runs before and after,
  and the original is kept in `/var/lib/ngitool/compose-backups/<app>/`.
- A plain `docker compose up -d` in the project keeps the app routed —
  **commit that change in your project.**
- `ngitool app detach` and `app unlink` remove exactly those lines again. If
  they go missing (a `git checkout`), `app ls` and doctor say so and
  `ngitool app fix` writes them back.
- Apps linked by older versions with an override file keep working until
  `ngitool app inline --all` (try `--dry-run` first) moves the lines into
  the project.

## The edge stack

When a server has no nginx in front yet, `ngitool edge init` creates one: an
nginx and a certbot container in Docker Compose, from files embedded in the
binary.

```
/opt/ngitool/edge/
├── compose.yaml            nginx (:80/:443) + certbot (renews every 12h)
├── .env                    ACME_EMAIL, HTTP_PORT, HTTPS_PORT, EDGE_NETWORK, SERVER_IP
├── conf/                   nginx config, mounted read-only at /etc/nginx/edge
│   ├── sites/00-default.conf   unknown hosts get nothing
│   └── sites/<host>.conf       written by NgiTool
├── www/<folder>/           static sites (--to static:<folder>)
├── data/                   letsencrypt, certs, acme
└── secrets/                DNS tokens certbot uses for DNS-01 (0600)
```

`ngitool edge up|down|restart|status`, `edge logs [host]` (status codes
coloured), `edge cf-sync` (Cloudflare IP ranges) and `edge upgrade-assets`
(what a newer NgiTool would change in the stack's files — your routes,
certificates and sites are never touched). Processes on the host are reached
at the stack network's gateway IP; `--to port:PORT` handles that for you.

## Load balancing

Two or more targets make a **pool**:

```bash
ngitool route add api.example.com --to container:api1:80 --to container:api2:80 --method least_conn
```

| Method | `--method` | Use it for |
|---|---|---|
| Least connections | `least_conn` | uneven or long requests — the default for two or more |
| Round robin | `round_robin` | even, stateless traffic |
| IP hash | `ip_hash` | simple stickiness when clients connect directly |
| Consistent hash | `hash --hash-key $request_uri` | caches, sticky sessions by a key |
| Random, two, least connections | `random_two` | many members, several proxies in front |

- Members take options: `--to container:api3:80,weight=3,max_fails=2`, or
  `,backup` / `,down`.
- Behind Cloudflare, `--sticky cloudflare` hashes on the visitor's real IP.
- Members are named, never addressed by IP. On nginx ≥ 1.27.3 names resolve
  at runtime, so nginx starts even when a member is down — only that route
  answers 502.
- `ngitool pool check` requests every member from nginx's own network;
  `pool member add|rm|weight|backup` changes a pool in place.

## Command reference

`ngitool help <command>` shows every flag; lists take `--json`.

| Area | Commands |
|---|---|
| Routes | `route add\|ls\|edit\|enable\|disable\|rm`, `rm [host[/path]]` (`--domain`, `--app`, `--cert`, `--www`), `reset` |
| Pools | `pool ls\|show\|check\|drain\|undrain\|switch\|rm`, `pool member add\|rm\|weight\|backup` |
| Apps | `app link\|scan\|ls\|show`, `app up\|restart\|recreate\|rebuild\|pull\|stop\|down\|logs\|ps`, `app attach\|detach\|fix\|inline\|unlink` |
| Edge stack | `edge init\|up\|down\|restart\|status\|logs\|cf-sync\|upgrade-assets`, `www ls\|rm` |
| Certificates | `cert ls\|add\|renew\|rm\|aop\|consolidate`, `certbot [args…]` |
| DNS | `dns providers`, `dns account add\|ls\|show\|verify\|edit\|rm`, `dns zones`, `domain add\|edit\|ls\|rm` |
| Apply | `diff`, `apply`, `rollback [instance] [snapshot]`, `test`, `reload` |
| Instances | `scan`, `instances`, `inspect [id]`, `instance adopt\|release\|externalize` |
| Server | `doctor`, `migrate edge <dir>` |
| NgiTool | `tui`, `menu`, `version`, `update`, `completion bash\|zsh\|fish`, `uninstall` |

Global flags: `--yes`/`-y` skips confirmations, `--force` with `--yes` also
skips typed ones, `--no-color` (or `NO_COLOR=1`) prints plain text.

## How changes are applied safely

- **One transaction.** Diff → confirm → snapshot → write (staged, then
  swapped) → `nginx -t` → reload → a real request to every changed route. A
  failure at any step restores the snapshot and reloads the old config.
- **Markers.** Every file NgiTool writes starts with `# Managed by NgiTool`
  and a hash of its body. Files without it are never rewritten or deleted.
  In an nginx it did not create, NgiTool adds one `include` line (or none,
  when `conf.d/*.conf` is already included); `instance release` removes it.
- **Hand edits** to NgiTool's files are detected by their hash: keep them,
  overwrite them, or stop.
- **Snapshots** of the last 20 applies per instance live in
  `/var/lib/ngitool/backups/`; `ngitool rollback` restores one.
- **Secrets** (tokens, private keys) are written 0600 and never printed or
  logged.
- **Known situations** each have an ID (`RP-07`, `LB-03`, …), printed with
  the message and listed in [docs/edge-cases.md](docs/edge-cases.md).

## Files, configuration and environment

| Path | What |
|---|---|
| `/etc/ngitool/config.json` | settings (`updateCheck`, `pruneAfterNoCache`, `snapshots`, …) |
| `/etc/ngitool/dns/<account>.json` | DNS account tokens (0600) |
| `/var/lib/ngitool/state.json` | instances, routes, pools, apps, certificates, domains |
| `/var/lib/ngitool/backups/` | apply snapshots |
| `/var/lib/ngitool/compose-backups/` | compose files as they were before NgiTool edited them |
| `/var/cache/ngitool/` | scan cache, update check |
| `/opt/ngitool/edge/` | the default edge stack |
| `~/.config/ngitool/tui.json` | the dashboard theme, per user |

| Variable | Effect |
|---|---|
| `NGITOOL_ROOT=/dir` | move all state under `/dir/etc`, `/dir/lib`, `/dir/cache` (testing) |
| `NGITOOL_NO_UPDATE_CHECK=1` | no background update check |
| `NGITOOL_DOWNLOAD_BASE` | an offline mirror for updates (`<base>/<tag>/<asset>`) |
| `NGITOOL_THEME`, `NO_COLOR`, `NGITOOL_REDUCED_MOTION` | the dashboard's look |

## Updates

```bash
ngitool update --check              # exit 10 when a newer release exists
ngitool update                      # download, verify SHA-256, swap atomically
ngitool update --version v1.0.0     # pin (or downgrade); a plain update unpins
ngitool update --rollback           # back to the binary before the last update
```

Once a day at most, after a command finishes, NgiTool checks GitHub Releases
in the background and mentions a newer version in one line. Turn it off with
`"updateCheck": false` in `/etc/ngitool/config.json`.

## Troubleshooting

| Symptom | Likely cause | What to do |
|---|---|---|
| **502** | the member is down, not on nginx's network, or listens on another port | `ngitool route ls`, `ngitool pool check <pool>`, `ngitool app ls` |
| 502 after `docker compose up` by hand | NgiTool's lines are gone from the compose file, or the app still uses an old override | `ngitool app fix <app>`, or `ngitool app inline <app>` |
| **413** Request Entity Too Large | an upload bigger than the route allows (50 MB by default in the edge stack) | `ngitool route edit <host> --body-size 500m` |
| Cloudflare **525** | no certificate for the name, or AOP on in nginx but off in Cloudflare | `ngitool cert ls`, `ngitool cert aop <name> off` |
| Cloudflare **526** | the certificate is not valid for Full (strict) | Origin CA or Let's Encrypt: `ngitool cert add` |
| Redirect loop behind Cloudflare | SSL mode "Flexible" | set Cloudflare SSL/TLS to Full (strict) |
| Let's Encrypt HTTP-01 fails | DNS points elsewhere, port 80 closed, or "Always Use HTTPS" in Cloudflare | the preflight names the host and the reason; or use `--challenge dns` |
| `network edge … could not be found` | the edge stack was never created on this server | `ngitool edge init --start` |
| A DNS account fails to verify | wrong token or missing scopes | `ngitool dns account verify <name>`, `ngitool doctor` |

## Migrating from nginx-edge

A directory managed by the old Node `edge` CLI moves under NgiTool in place,
without downtime:

```bash
ngitool migrate edge /srv/nginx-edge --dry-run   # the mapping, nginx -t, the effective config compared
ngitool migrate edge /srv/nginx-edge             # one transaction, with a full backup first
```

The runbook, rollback and the old → new command table are in
[docs/migration.md](docs/migration.md).

## Contributing

```bash
make build      # dist/ngitool
make check      # gofmt, vet, tests, build and the binary size budget — the gate for every change
```

The code is `cmd/ngitool` (wiring only) and `internal/*`: `cli` (one file
per command group), `tui` (the dashboard), `discover`, `nginxconf`,
`render`, `apply`, `compose`, `edge`, `certs`, `dns`, `cloudflare`, `state`.
Terminal UX rules are in [docs/ux.md](docs/ux.md), known situations in
[docs/edge-cases.md](docs/edge-cases.md), and changes in
[CHANGELOG.md](CHANGELOG.md). Issues and pull requests are welcome.
