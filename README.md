# Caddy Proxy Manager

Caddy Proxy Manager (CPM) is a proxy manager for homelabs - similar to NGINX Proxy Manager, but for [Caddy](https://caddyserver.com). Manage reverse proxies, redirects, headers, snippets, plugins, and users through a simple web UI.

CPM talks to Caddy via the **Caddy Admin API**, stores everything in SQLite, and generates a Caddyfile that it pushes to Caddy.

## Docker images

| Image | What’s inside | When to use |
|---|---|---|
| `ghcr.io/r0gger/cpm:latest` | **All-in-one** — CPM + Caddy in one container | Default. Simplest setup. |
| `ghcr.io/r0gger/cpm-app:latest` | **App only** — CPM without Caddy | Caddy already runs via systemd (or a separate container). |

```bash
docker pull ghcr.io/r0gger/cpm:latest      # all-in-one (default)
docker pull ghcr.io/r0gger/cpm-app:latest  # app only
```

## Quick start

### All-in-one (`cpm:latest`)

CPM and Caddy share one container. Ports `80`, `443`, `443/udp`, and `8080` are published. Open `http://<host>:8080` and create the admin account.

```bash
docker compose up -d
```

See [docker-compose.yml](docker-compose.yml).

Without Compose:

```bash
docker run -d --name cpm --restart unless-stopped \
  -p 80:80 -p 443:443 -p 443:443/udp -p 8080:8080 \
  -v cpm_data:/data -v caddy_config:/config -v caddy_etc:/etc/caddy -v file_server:/file_server \
  ghcr.io/r0gger/cpm:latest
```

Defaults already set: Admin URL `http://localhost:2019`, config mode **File + load** in `/etc/caddy`, logs via `127.0.0.1:9514`.

### App only (`cpm-app:latest`) — Caddy via systemd

Use this when Caddy runs on the host (systemd) or in another container. CPM only manages the UI and writes/pushes config.

```bash
docker compose -f docker-compose.app.yml up -d
```

See [docker-compose.app.yml](docker-compose.app.yml). Set `CPM_CADDY_ADMIN_URL` to the host IP (not `localhost` — that points at the container). Mount `/etc/caddy` so CPM can write the Caddyfile.

One-time host permissions:

```bash
sudo chgrp -R caddy /etc/caddy
sudo chmod 2775 /etc/caddy
sudo apt install acl                      # if setfacl is missing
sudo setfacl -m u:65532:rwx /etc/caddy   # CPM runs as uid 65532
```

Minimal Caddyfile so the Admin API is reachable:

```
{
	admin 0.0.0.0:2019
}
```

> **Security:** the Caddy Admin API has no auth. Never expose or port-forward port `2019` (including with `admin 0.0.0.0:2019`). Keep it on LAN / Docker network only.

### Without Docker

```bash
go build -o cpm ./cmd/cpm
CPM_DATA_DIR=./data CPM_CADDY_ADMIN_URL=http://localhost:2019 ./cpm
```

## Environment variables

| Variable | Default | Description |
|---|---|---|
| `CPM_PORT` | `8080` | Web UI port |
| `CPM_DATA_DIR` | `./data` (`/data` in Docker) | DB, `secret.key`, logs |
| `CPM_CADDY_ADMIN_URL` | — | Initial Caddy Admin URL (then managed on Global) |
| `CPM_SECRET` | auto-generated | Session cookie key |
| `CPM_LOG_LISTEN` | `:9514` | TCP address for Caddy logs |
| `CPM_LOG_ALLOW` | — (anyone) | Allowed log source IPs/CIDRs |
| `CPM_CONFIG_MODE` | `memory` | Initial storage: `memory` or `file` |
| `CPM_CONFIG_DIR` | — | Dir where CPM writes the Caddyfile |
| `CPM_CADDY_CONFIG_DIR` | same as `CPM_CONFIG_DIR` | Same dir as Caddy sees it |
| `CPM_LOG_ADDRESS` | — | Initial “Logs to CPM” address |
| `CPM_ADMIN_LISTEN` | `0.0.0.0:2019` | Initial Admin listen address |
| `CPM_CADDY_RUN` | — | Command CPM uses to start Caddy (all-in-one only) |

## How it works

1. On every change, CPM regenerates the full Caddyfile from the database.
2. It validates via `POST /adapt`. If Caddy rejects it, the change is **not** saved.
3. It loads the config via `POST /load`. In **File + load** mode, files are written first.
4. Each loaded version is kept in history (last 50) for rollback on the Global page.
5. If Caddy is unreachable, the change is still saved with a warning — use **Re-apply** later.

### Config storage

The database (in `CPM_DATA_DIR`) is always the source of truth: every setting, host and snippet lives there, in both modes. When CPM starts and has managed Caddy before, it loads the config from the database into Caddy again. So recreating the container keeps everything, as long as the `/data` volume is kept.

The storage mode only decides what happens when **Caddy restarts on its own** while CPM keeps running, for example `systemctl restart caddy` or a separate Caddy container.

| Mode | Behavior | After a Caddy-only restart |
|---|---|---|
| **Memory** (default for app-only) | Load via Admin API only | Empty until **Re-apply** or the next change, unless Caddy runs with `--resume` |
| **File + load** (default for all-in-one) | Also write Caddyfile + imports to disk, then load | Caddy reads the same files, even when CPM is not running |

Caddy itself saves every loaded config to `autosave.json` (in `/config`), but only reads it back with `--resume`.

### Setup by scenario

| Scenario | Image | Config dir | Admin URL |
|---|---|---|---|
| All-in-one container | `cpm` | `/etc/caddy` | `http://localhost:2019` |
| Caddy on host (systemd), CPM in Docker | `cpm-app` | `/etc/caddy` (bind-mounted) | `http://<host-ip>:2019` |
| Both in Docker | `cpm-app` | shared volume on `/etc/caddy` | `http://caddy:2019` |
| Both on host | binary | `/etc/caddy` | `http://localhost:2019` |
| Caddy on another machine | `cpm-app` | use **Memory** | remote Admin URL |

## Features

- **Proxy / redirect hosts** — domains, TLS scheme, upstreams, headers, snippets, per-host plugins
- **File servers** — serve static files and directory listings per domain (see below)
- **Headers & snippets** — named reusable sets; apply to all hosts or per host
- **Error pages** — custom 404/503 HTML; catch-all for unknown hosts
- **Caddyfile import** — paste an existing Caddyfile (merge or replace)
- **Plugins** — DNS providers, Dynamic DNS, CrowdSec, rate limit, GeoIP, cache, Defender, Spamhaus DROP, and more (must be in your Caddy build)
- **Logs** — system and per-host access logs over TCP (`9514`); never expose that port publicly
- **Up/down status** — a live dot per source and destination in the proxy host list (see below)
- **Users** — admin-managed accounts

### Up/down status

CPM checks the source (first domain) and the destination (upstream) of every enabled proxy host with an HTTP request every 30 seconds. Any 2xx, 3xx or 4xx response counts as up. A 5xx response, a timeout (5 s) or a connection or certificate error counts as down. Wildcard domains are not checked and show a grey dot. Changes appear in the open proxy host list right away. The checks can be switched off with the **Up/down** button above the list or on **Settings**, where the interval can also be changed (10–3600 s).

The checks run from the CPM container, so it must be able to reach the hosts:

- With `cpm-app`, `localhost` means the CPM container itself; use an address that is reachable from it.
- The source check requests your own public domains from inside your network. Without hairpin NAT on the router, the source dot is red while the site works fine from outside. A local DNS entry for the domain solves this.

### File servers

A file server host serves one folder below the file server root (default `/file_server`, changeable on **Settings**). The folder defaults to the first domain:

```
files.example.com {
	root * /file_server/files.example.com
	file_server browse
}
```

The all-in-one Compose file mounts the `file_server` volume on `/file_server` (or bind `./file_server`). Put your files in `<root>/<folder>`. CPM creates the folder when you save the host, as long as it can reach the root itself. With `cpm-app`, the root is the path as Caddy on the host sees it, so mount it into CPM as well if you want CPM to create the folders. **Directory listing** (`browse`) can be switched off per host.

**Files** (in the host menu, or click the folder path) manages the files from the browser. You can browse folders, upload files (up to 2 GB per upload, with an option to extract `.zip` files in place), download a file or a whole folder as a zip, create folders and delete files or folders. This also works with named volumes. CPM must be able to reach the root itself, which is always the case in the all-in-one image. Without the UI, `docker cp ./site/. cpm:/file_server/example.com/` does the same.

The all-in-one image `ghcr.io/r0gger/cpm:latest` ships with all supported plugins built in. To change the set, override `CADDY_PLUGINS` in Compose `build.args` (space-separated modules, empty = official Caddy without plugins) and rebuild. Or base on your own image with `CADDY_IMAGE`.

### Catch-all for unknown hosts (404)

On **Error Pages**, the catch-all decides what Caddy shows for a domain that points to your server but has no host in CPM: the **404 page**, **No response (444)**, a **Redirect** or **Custom HTML**. By default this only applies to HTTP.

**Also catch HTTPS** extends it to HTTPS. During the TLS handshake Caddy must present a certificate before it knows which site is requested, so you enter a **Catch-all domain**. That domain gets a normal certificate, and Caddy presents it for every unknown name (`fallback_sni`). Caddy never creates certificates for unknown names, so there is no on-demand TLS and no certificate abuse:

```
{
	fallback_sni *.example.com
}

*.example.com {
	import cpm_default_site
}

https:// {
	import cpm_default_site
}
```

Which domain to use:

| Catch-all domain | Unknown subdomain (`bla.example.com`) | Other domain or the bare IP |
|---|---|---|
| `404.example.com` | Certificate warning (name mismatch), then the catch-all | Certificate warning, then the catch-all |
| `*.example.com` | Valid certificate, catch-all without warning | Certificate warning, then the catch-all |

Use the wildcard if your domain sends HSTS with `includeSubDomains` (common in security header sets, often with `preload`). Browsers then refuse a certificate warning on every subdomain without the option to continue, so an unknown subdomain needs a valid certificate. Existing hosts below the wildcard keep their own content and may share the wildcard certificate.

#### Wildcard certificate with Cloudflare

Let's Encrypt only issues wildcard certificates through the DNS challenge. For a domain on Cloudflare:

1. In Cloudflare, go to **My Profile → API Tokens → Create Token** and pick the **Edit zone DNS** template. Grant **Zone → DNS → Edit** and **Zone → Zone → Read**, limited to your zone under **Zone Resources**.
2. In CPM, paste the token on **Settings** in **Cloudflare API token** and save.
3. On **Plugins**, enable **Cloudflare DNS** (`github.com/caddy-dns/cloudflare`, built into the all-in-one image). CPM adds `acme_dns cloudflare <token>` to the global options.
4. On **Error Pages**, choose a catch-all response, enable **Also catch HTTPS**, enter `*.example.com` as the catch-all domain and save.
5. Optional: add a DNS record `*` (A/AAAA to your server) if unknown subdomains should reach the catch-all. The DNS challenge itself does not need it.

`acme_dns` is global: from then on Caddy requests **all** certificates through Cloudflare DNS. Every domain on this Caddy must therefore be in a zone the token can edit, or its certificates can no longer be issued or renewed.

If a domain served a certificate from "Caddy Local Authority" before you switched to this setup (from the old on-demand catch-all), restart Caddy once. The old certificate stays in Caddy's memory until then and blocks the real certificate.

## Upgrade from SCPM

CPM was formerly SCPM. On upgrade:

- `scpm.db` is renamed to `cpm.db` automatically
- Old `SCPM_*` env vars still work if the matching `CPM_*` var is unset
- `docker-compose.app.yml` keeps the `scpm_data` volume name
- Cookies were renamed — users must log in once

## Development

```bash
go test ./...
go test ./internal/caddy -run . -update   # update generator golden files
```

```
cmd/cpm/           main
internal/config/   environment variables
internal/db/       SQLite + migrations
internal/models/   data model and repositories
internal/caddy/    Caddyfile generator, Admin API, apply/rollback, plugins
internal/logs/     log collector (TCP)
internal/auth/     sessions, passwords, CSRF
internal/web/      HTTP handlers
web/templates/     Tabler templates
web/static/        frontend assets
```

## License

CPM is released under the [MIT License](LICENSE).

Bundled third-party components keep their own licenses: [Caddy](https://github.com/caddyserver/caddy) (Apache-2.0, all-in-one image), [Tabler](https://github.com/tabler/tabler) and [Tabler Icons](https://github.com/tabler/tabler-icons) (MIT), [CodeMirror](https://codemirror.net) (MIT).
