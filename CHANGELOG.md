# Changelog

All notable changes to NgiTool. Versions follow [semantic versioning](https://semver.org);
`ngitool update` installs them from GitHub Releases.

## v1.0.0-test.5 — 2026-12-10

### Added

- **`ngitool route www <host> [serve|redirect|off]`** changes what
  `www.<host>` does on an existing route and nothing else: serve the site
  on both names, answer `www.<host>` with a 301 to `<host>`, or stop
  answering it. When the route's certificate does not cover `www.<host>`
  it offers one that does, or issues a new one (`--issue letsencrypt`,
  `--cert NAME` off a terminal), and says when the old certificate is left
  unused. In the dashboard: select a route, `/www`.
- **Redirect www to the bare domain.** `route add` and `route edit` take
  `--www-redirect` next to `--www` and `--no-www`; the rendered config
  gives `www.<host>` its own server on 443 and 80 that redirects to
  `<host>`, keeping the path and query.

### Fixed

- `route add` and `route edit` now ask about `www.<host>` for a domain's
  own name. The question used to come after the certificate and was
  skipped whenever that certificate covered only `<host>` — which is every
  Let's Encrypt certificate issued for one name — and when the wizard had
  just issued one. It now comes before the certificate, so a new
  certificate covers both names, and on `edit` it is asked whenever www is
  on, so it can be turned off.
- The DNS reminder says "needs" for one name.

## v1.0.0-test.4 — 2026-12-04

NgiTool no longer needs, or keeps, any DNS credentials. You create DNS
records yourself; NgiTool tells you which ones, and reads each domain's
public NS records to know which DNS it is on.

### Added

- **Which DNS is a domain on?** `route add` asks once per domain, with the
  DNS host its NS records name already selected (Cloudflare, DigitalOcean,
  Hetzner, Route 53, Google, Azure, GoDaddy, Namecheap, Porkbun, OVHcloud,
  Vercel, Linode, Vultr, ArvanCloud or another), and records it.
  `--dns-host` answers it off a terminal; on Cloudflare `--dns proxied` or
  `--dns dns-only` says how you set the record.
- **Cloudflare Origin CA without a token.** Choosing Origin CA prints the
  steps in Cloudflare's dashboard and asks you to paste the certificate and
  its key (or a file path for each); `--cert-file`/`--key-file` do the same
  off a terminal. A certificate for `example.com` + `*.example.com` becomes
  the domain's zone certificate and every later subdomain reuses it.
- `domain add` detects the DNS host (`--dns-host` to name it) and can
  import the Origin CA certificate (`--issue origin`); `domain edit
  --dns-host`; `domain ls` shows the recorded DNS host next to what the
  name servers say now. `ngitool dns …` is the same command.
- Dashboard: the DNS section lists every domain — recorded, or used by a
  route — with its DNS host, name servers, zone certificates and routes,
  and flags a domain whose name servers moved. `/lookup` refreshes it.
- After a route is added, NgiTool prints the A record to create (with the
  server's IP and, on Cloudflare, the cloud colour); `rm` names the records
  you can delete.

### Removed

- DNS accounts (`dns account add|ls|show|verify|edit|rm`, `dns providers`,
  `dns zones`) and the Cloudflare, DigitalOcean, Hetzner and manual
  drivers. NgiTool never creates, changes or deletes DNS records.
- Let's Encrypt DNS-01 (`--challenge dns`) and the certbot DNS hook:
  Let's Encrypt is HTTP-01 only, so it issues no wildcards. For a wildcard,
  import one (`--kind origin` behind Cloudflare, `--kind custom`).
- Automatic Origin CA issuing through the Cloudflare API.
- `edge init` no longer asks for a Cloudflare token.
- `--account`, `--token-file`, `--no-token` and `--purge-dns` are accepted
  but do nothing (deprecated).

### Upgrading

- state.json moves to schema 7: DNS accounts are dropped and each domain
  keeps the DNS host it was on (a Cloudflare account becomes `cloudflare`).
  Certificates and routes are unchanged.
- Token files are left on disk (`/etc/ngitool/dns/`, the edge stack's
  `secrets/`) and the edge stack is not changed, so renewals of DNS-01
  certificates issued through Cloudflare by an earlier release keep
  working. DNS-01 certificates issued through DigitalOcean or Hetzner can
  no longer renew: replace them (`ngitool cert add … --kind origin|custom`,
  or HTTP-01 per host).

## v1.0.0-test.3 — 2026-12-04

### Fixed

- DNS: a domain moved to another DNS account (`domain edit`, or an account
  removed with `--force`) no longer keeps the old provider's zone ID, which
  made every later record and DNS-01 call on Hetzner or Cloudflare fail
  with "not found". A zone recorded without an ID is looked up again.
- DNS: setting a host's A record leaves exactly one record, on this
  server's IP. A second, stale A record used to stay (part of the traffic
  went to the old address), and on Cloudflare an update onto an address
  that already existed was refused as a duplicate.
- Hetzner: every change waits for its action to finish and retries while
  the zone is locked by the previous one, so the apex and wildcard
  DNS-01 challenges (and a host with its `www`) no longer race and leave
  TXT values behind.
- Cloudflare: account-owned API tokens are accepted (they fail the
  user-token check but can list zones).
- Removing a route no longer deletes DNS records that point at another
  server: only a host whose A records all point at this server's
  `SERVER_IP` loses them; otherwise they are left with a warning.
- `dns account edit --token-file` also rotates an edge stack's own
  `secrets/cloudflare.ini` when `edge init` filled it from that account,
  so certificate renewals keep working with the new token.
- Help: `route add` lists the `app:` and `static:` targets; `cert add`
  says DNS-01 goes through the zone's DNS account, not only Cloudflare.

### Changed

- README rewritten: highlights, a quickstart, everyday tasks, a clear
  guide to Cloudflare proxied vs DNS-only records and which certificate
  each needs, a provider matrix, files and environment variables.


### Added

- The dashboard: `ngitool` with no arguments on a terminal (and `ngitool
  tui [--interval D] [--theme T]`) opens a full-screen view of everything
  NgiTool manages — Overview, Routes, Apps, Pools, Certificates, DNS, Edge &
  instances, Doctor — refreshed as it changes (state every 2 s, containers
  every 5 s, route health from the last probes; `c` checks every route now,
  `d` runs doctor). Rounded panels that reflow by width (one panel under 60
  columns, detail below at 60–99, side by side from 100), a `/` command bar
  with completion, help and confirm modals, toasts, mouse support. Every
  action runs the matching `ngitool` command with the terminal handed over,
  so wizards, diffs and confirms are the CLI's own; removals ask first, No by
  default. Three themes (`ngitool`, `teal`, `violet`), dark and light; `t`
  switches and saves the choice in `~/.config/ngitool/tui.json` (per user).
  Read-only without root. See README "The dashboard".
- `ngitool menu`: the classic grouped menu, which `ngitool` used to open.

- Compose networks in place: attaching a service to nginx's network now adds
  a few lines to the project's own compose file (the file that defines its
  `image:` or `build:`), each ending in `# ngitool` — the service's network
  with its alias and the external network entry. Nothing else in the file
  changes; the diff is shown first, `docker compose config -q` runs before
  and after, the original is kept in `/var/lib/ngitool/compose-backups/`,
  and owner and mode are kept. A plain `docker compose up -d`, `up -d
  --build` or `down && up -d` in the project now keeps the service on the
  network and its routes answering. Commit the change in your project.
- `ngitool app detach <app> <service>` takes those lines out again (a
  network list NgiTool turned into a map comes back as the list); `app
  unlink` and `rm --app` do the same for every service of the app.
- `ngitool app inline [app…|--all] [--dry-run]` moves an app's old override
  file (`/var/lib/ngitool/overrides/<app>.yaml` or a migrated
  `apps/<app>/edge.override.yaml`) into the project's compose file and
  deletes it; nothing is recreated. doctor "Compose overrides" lists the
  apps still on one.
- `app rebuild --no-cache` prunes Docker's build cache right after the build
  and prints the space reclaimed: dangling cache only by default
  (`pruneAfterNoCache` in config.json: `dangling`, `all`, `off`; `--prune`
  for one run). A failed prune is a warning.

- DNS accounts: any number of named accounts of pluggable DNS providers —
  `cloudflare`, `digitalocean`, `hetzner` (the Hetzner Cloud API) and `manual`
  (no API: records are printed). `ngitool dns providers`, `dns account
  add|ls|show|verify|edit|rm`, `dns zones`. Tokens are verified, kept in
  `/etc/ngitool/dns/<name>.json` (0600) and never printed.
- Each domain records the DNS account that owns its zone (asked of every
  account, remembered; two accounts seeing one zone need `--account`).
  `domain add`, `domain edit`; `domain ls` shows the account and certificates.
- One certificate per zone: `route add` reuses the zone's certificate
  (`example.com` + `*.example.com`) with no issuance, issues it for the
  first host (Origin CA for proxied Cloudflare hosts, Let's Encrypt DNS-01
  otherwise), and reissues it with `*.sub.example.com` for deeper hosts.
  Zones without a DNS API keep per-host HTTP-01 certificates.
- `ngitool cert consolidate [--zone Z] [--dry-run] [--remove-old]` moves the
  routes of each zone onto its zone certificate.
- Let's Encrypt DNS-01 through every provider: Cloudflare with a per-account
  credentials file, DigitalOcean and Hetzner through certbot's manual hooks
  running `ngitool dns acme-hook` in the certbot container, which waits for
  the TXT record on the zone's authoritative name servers.
- doctor "DNS & certificates": account tokens and missing permissions, zones
  without an account, routes not on their zone certificate, certificates
  expiring within 21 days, edge stacks on the old certbot mount.

### Changed

- `ngitool` with no arguments on a terminal opens the dashboard instead of
  the menu (`ngitool menu`; a `TERM=dumb` terminal still gets the menu). Off
  a terminal it prints the help, as before.
- The terminal libraries moved to the Charm v2 generation (Bubble Tea,
  Bubbles, Lip Gloss and huh v2). Prompts look and behave as before; the
  terminal's background is now asked only when colour is on.

- NgiTool no longer writes compose override files; compose runs pass only the
  project's own `-f` files (an app's old override stays the last `-f` until
  `app inline`). An app is "detached" only when an attached service is off
  its network or lacks its alias; started with other `-f` files is a note.
  DOCK-07 now means NgiTool's lines are gone from the compose file ("lines
  missing"); `app fix` writes them back and recreates only what left the
  network. `app attach --how` is `edit` (default) or `manual`.
- `instance externalize` mounts the copied config through marked `volumes:`
  lines in the project's compose file instead of an override.
- `migrate edge` keeps each app's `edge.override.yaml` as its override and
  points at `app inline` (MIG-04) instead of copying it to
  `/var/lib/ngitool/overrides/`.
- state.json schema 6: an app's `overridePath` becomes `legacyOverride`;
  attached services and mounts record the compose file (and network key)
  holding NgiTool's lines. The original is kept as `state.json.schema-5.bak`.
- state.json schema 5 (`dnsAccounts`; domains gain `account` and `certs`).
  The original is kept as `state.json.schema-4.bak`. Existing routes,
  certificates and renewals keep working unchanged; an edge stack's
  `secrets/cloudflare.ini` is offered as a Cloudflare account at first use.
- The edge stack's certbot mounts `secrets/` and the ngitool binary;
  `edge up` offers the change to existing stacks (`/secrets/cloudflare.ini`
  keeps resolving for existing renewal configs).
- `edge init --token-file` saves the token as a DNS account (or reuses the
  one holding it), and offers saved Cloudflare accounts instead of asking.
- `ngitool certbot renew` accepts NgiTool's own DNS-01 hook command.

## Review fixes 2026-11-08 (first released in v1.0.0-test.3)

### Added

- `ngitool route check [host…] [--json]` and `ngitool status`: probe every route
  now through its instance, save the result, exit 1 when one answers 502/503/504
  or cannot be reached. `route ls` marks probes older than 24 h as stale.
- doctor "Routes & pools": validates every pool and route against today's
  containers (shared names RP-25, apps whose files are gone DOCK-10, the same
  target twice in one pool).
- `diff --json`.

### Fixed

- App members whose stored host is not their alias are resolved again, so a
  bare service name other containers share (`web`) is refused (RP-25).
- Values that would inject nginx directives are refused (RP-26): regex hosts,
  member names, hash keys, error pages, upstream SNI/CA, certificate names.
- Paths that differ only in `/` vs `-` get their own location file; wildcard and
  regex hosts get a glob-safe location directory.
- Adopting a hand edit that adds a block or changes a rendered directive is
  refused instead of flattening it into `location /`.
- Ctrl-C during an apply restores the snapshot; reload failures are read only
  from error-log lines; snapshots restore nginx-readable modes and live in one
  directory per instance; adopt refuses a directory another instance owns;
  long generated pool names stay valid; `route rm` re-checks pools under the lock.
- Duplicate pool members (same container and port) are refused; `pool check`
  runs inside the instance's network namespace and exits 1 on failure; include
  globs skip dotfiles like nginx; `edge logs <host>` keeps the error lines;
  `rm` stops apps only after nginx accepted the change; a container on the
  attached network with its alias is not "detached"; routes through
  `container:` members count for their app; sudo users are "me" in `app link`.
- Update channel: a prerelease build follows prereleases; doctor says why no
  release qualifies; release and mirror URLs must be https.

### Security

- `ngitool certbot` passes only safe subcommands (no hooks, no config dirs).
- Edge stack directories must be root-owned and not group/other-writable; the
  token and cf-sync files are never written through a symlink.
- `uninstall --purge` removes only NgiTool's own three directories.
- Cloudflare IP ranges must be real CIDRs (no /0).
- install.sh runs only when fully downloaded, verifies the new binary before
  replacing the old one (kept as `ngitool.prev`), and refuses non-https.
- Edge assets: Mozilla-intermediate TLS 1.2 ciphers, certbot renew logs kept,
  `no-new-privileges` on both services, start.sh logs a failing `nginx -t`.
- CI: read-only token except the release job, no persisted credentials,
  latest Go 1.27.x patch, govulncheck.

## v1.0.0

NgiTool replaces the Node `edge` CLI of nginx-edge with one static Go binary,
`ngitool` (alias `ngt`), that manages **every nginx on the server** for reverse
proxy and load balancing — host-installed nginx, nginx in containers and Compose
projects, and its own edge stack.

### Install and update

- One-line install (`curl … install.sh | sh`) for Linux amd64, arm64 and armv7;
  pin a version with `NGITOOL_VERSION`, install elsewhere with `NGITOOL_PREFIX`.
- `ngitool update` downloads, verifies the SHA-256 against the release's
  checksums and swaps the binary atomically; `--check`, `--version vX.Y.Z` to pin
  or downgrade, `--rollback` to the previous binary. A background check (at most
  once a day, never blocking) mentions new releases; turn it off in
  `/etc/ngitool/config.json` or with `NGITOOL_NO_UPDATE_CHECK=1`.
- `ngitool uninstall` (and `--purge` for its data), `ngitool doctor`, shell
  completion, `--json` on every list.

### Find every nginx

- `ngitool scan`, `instances`, `inspect`: host masters (systemd or not, several at
  once, source builds, openresty, Angie, Tengine), plain containers, Compose
  services (running, stopped, or only defined), with their config parsed
  (includes, globs, symlinks, maps), the front door on :80/:443, and what NgiTool
  may do to each one (read, test, reload, write) — with the reason when not.

### Routes and load balancing

- `ngitool route add` — a wizard (or flags) for a host or `host/path`: targets
  from a checklist of linked apps, Compose services, containers, host ports and
  static folders; two or more targets make a pool.
- Pools with round robin, least connections, IP hash, consistent hash or random
  two; weights, backups, `max_fails`, drain and undrain, blue/green `pool switch`,
  and `pool check` for member health.
- WebSocket, streaming, body size, timeouts, extra headers, HTTPS and gRPC
  upstreams, strip-prefix paths, apex + www, plain HTTP alongside HTTPS.
- Container names resolve at runtime (`resolve` on nginx ≥ 1.27.3), so one app
  being down never stops nginx.

### Safe changes

- Every change goes through one transaction: diff, snapshot, write, `nginx -t`,
  reload, a probe of each route — and the snapshot comes back on any failure.
- Only files with NgiTool's marker are ever rewritten; hand edits are detected and
  can be adopted or overwritten; `ngitool rollback` restores any snapshot.

### Compose apps

- `ngitool app link` / `scan` finds every Compose project on the server (any file
  name, any layout, any owner); `app up`, `restart`, `rebuild`, `pull`, `down`,
  `logs` show the exact command and stream its output.
- An app joins nginx's network through NgiTool's own override file — the
  project's files are never edited — and `app fix` repairs apps started without it.

### The edge stack

- `ngitool edge init` writes NgiTool's own nginx + certbot stack (default
  `/opt/ngitool/edge`) from files inside the binary, and asks for the Docker
  network, the Cloudflare token (masked, verified), the ACME email and the public
  IP. `edge up`, `down`, `restart`, `status`, `logs [host]`, `cf-sync`, and
  `upgrade-assets` for later releases' stack files.
- Static sites from the stack's `www/` (`--to static:NAME`), `ngitool www ls|rm`.

### Certificates and Cloudflare

- `ngitool cert add`: Let's Encrypt with HTTP-01 (checked from the internet before
  Let's Encrypt is asked) or DNS-01 through Cloudflare (wildcards), Cloudflare
  Origin CA, your own certificate, or self-signed. `cert ls` with days left,
  `cert renew`, `cert rm`, `cert aop` for Authenticated Origin Pulls, and
  `ngitool certbot …`. The route wizard can issue a certificate on the spot.
- Cloudflare DNS records per host (proxied or DNS-only) from the route wizard,
  and the real-IP list kept current.

### Removal

- `ngitool rm` removes a domain, host, path, app, certificate or static folder
  with everything that depends on it, shown first; what becomes unused
  (certificates, folders, DNS records, app containers) is offered for deletion.
  `ngitool reset` removes everything NgiTool manages.

### Migrating from nginx-edge

- `ngitool migrate edge <dir> --dry-run` maps an nginx-edge directory (routes,
  certificates, domains with their Cloudflare zones, linked apps and their
  overrides) onto NgiTool, renders the result into a scratch copy, runs `nginx -t`
  and proves the effective config is unchanged; the real run takes the directory
  over in place, in one transaction. See [docs/migration.md](docs/migration.md).
- The Node `edge` CLI is gone; its `edge.json`-era behaviour lives on in NgiTool.
