# Plugins

Plugins add extra features to Caddy. CPM only writes the config for them: the plugin must be **built into your Caddy**. The all-in-one image already contains all of them.

If you enable a plugin that is missing from your Caddy build, Caddy rejects the config and CPM shows a message. Nothing breaks.

## Available plugins

The plugins are grouped by category on the **Activate & configure** tab.

### Analytics

| Plugin | What it does | Applies to |
|---|---|---|
| **Plausible Analytics** | Counts page views server-side, no JavaScript needed | Per host |
| **Umami Analytics** | Counts page views server-side, no JavaScript needed | Per host |

### DDNS

| Plugin | What it does | Applies to |
|---|---|---|
| **Dynamic DNS** | Updates your DNS records when your home IP changes | All hosts |

### DNS

| Plugin | What it does | Applies to |
|---|---|---|
| **Cloudflare DNS** | Certificates via Cloudflare DNS, needed for wildcards. Enter the token in the plugin or on **Settings > Certificates** | All hosts or per host |
| **DuckDNS** | Certificates via DuckDNS | All hosts or per host |
| **DigitalOcean DNS** | Certificates via DigitalOcean DNS | All hosts or per host |
| **Hetzner DNS** | Certificates via Hetzner DNS | All hosts or per host |
| **OVH DNS** | Certificates via OVH DNS | All hosts or per host |
| **GoDaddy DNS** | Certificates via GoDaddy DNS | All hosts or per host |
| **Google Cloud DNS** | Certificates via Google Cloud DNS | All hosts or per host |
| **Namecheap DNS** | Certificates via Namecheap DNS | All hosts or per host |
| **Amazon Route 53** | Certificates via Route 53 | All hosts or per host |
| **TransIP DNS** | Certificates via TransIP DNS | All hosts or per host |

You can enable several DNS plugins, but only **one** of them can apply to all hosts. See [DNS plugins](#dns-plugins).

### Security

| Plugin | What it does | Applies to |
|---|---|---|
| **Coraza WAF** | Web application firewall with the OWASP Core Rule Set | Per host |
| **Fail2ban** | Blocks IPs that fail2ban writes to a ban file | Per host |
| **GeoIP (MaxMind)** | Allows or denies visitors by country | Per host |
| **CrowdSec bouncer** | Blocks IPs based on CrowdSec decisions | Per host |
| **Rate limit** | Limits requests per visitor IP (default 100 per minute) | Per host |
| **Caddy Defender** | Blocks known AI scrapers and cloud bot networks | Per host |
| **Spamhaus DROP** | Blocks traffic from known criminal networks | Per host |

### Utilities

| Plugin | What it does | Applies to |
|---|---|---|
| **Cloudflare trusted proxies** | Shows the real visitor IP instead of Cloudflare's | All hosts |
| **WebDAV** | Serves a folder over WebDAV under a path such as `/webdav` | Per host |
| **Cache** | Keeps responses in memory for faster pages | Per host |

## How to enable a plugin

1. Open **Options > Plugins**, go to the **Activate & configure** tab, click the plugin, fill in its fields and switch it **On**. Each plugin shows short setup steps.
2. **All hosts** plugins work right away.
3. **Per host** plugins also need to be switched on for hosts:
   - for every host at once with **Apply to all hosts** on the **Hosts** tab of **Options > Plugins**, or
   - for one host in the **Plugins** tab of that host.
4. **DNS plugins** have their own **Apply to all hosts** switch in the plugin settings. See [DNS plugins](#dns-plugins).

## Plugin files

Some plugins need files: the GeoIP database, a TransIP or Google Cloud key, Coraza rule files, the WebDAV folder or the fail2ban ban file. Every enabled plugin that uses files gets its own folder in `.cpm-plugins` below the File Server root, for example `/file_server/.cpm-plugins/geoip`. It is part of the `file_server` volume, so the files survive a container update. Caddy never serves this folder to visitors, and no file host can use it.

1. Upload the files on the **Upload** tab of **Options > Plugins**. That tab lists enabled plugins, and disabled plugins that already have files. To enable a plugin that needs a file (such as TransIP), do everything in the plugin's own settings: switch it on, choose the file and save once. If enabling fails, CPM shows why and keeps your settings and file. If you delete a file that an enabled plugin uses, its settings show a warning until you choose another file.
2. On the **Activate & configure** tab, every path field offers a choice:
   - **Plugin folder**: pick an uploaded file. While the folder is still empty, the field only shows an upload button. For WebDAV, Coraza and Fail2ban CPM uses a fixed location in the folder: the folder itself, all `*.conf` files, and `banned-ips`.
   - **Custom path**: enter any path as Caddy sees it, for example a folder on a NAS for WebDAV. CPM does not create or check that path; in Docker it has to be mounted into the container.

Fields that already had a path before the plugin folder existed stay on **Custom path**. An enabled plugin whose file field is set to **Plugin folder** without a file is refused with a message, so Caddy never gets a broken config.

### GeoIP database from MaxMind

CPM can download the GeoLite2 database itself, so you do not have to upload anything:

1. Create a free account at [maxmind.com](https://www.maxmind.com/en/geolite2/signup) and a license key on your account page (**Manage License Keys**).
2. Open the GeoIP plugin, enter the **account ID** and **license key**, and choose **Country** (enough for country filtering) or **City** (larger).
3. Leave **Path to database** on **Plugin folder** and click **Download now**.

CPM downloads the `tar.gz`, unpacks it, stores only the `.mmdb` as `GeoLite2-Country.mmdb` or `GeoLite2-City.mmdb` in the plugin folder, selects it and reloads Caddy.

After that CPM keeps the database up to date, about four times a month:

- CPM checks 2 minutes after it starts and then every 6 hours.
- It downloads a fresh copy once the database is at least 7 days old, so a refresh happens between 7 days and 7 days plus 6 hours after the previous download. Clicking **Download now** counts as a refresh and starts the week again.
- This only happens while the plugin is enabled, the account ID and license key are filled in, and **Path to database** is on **Plugin folder** with the file CPM downloaded. If you pick another file or a custom path, CPM leaves it alone.

MaxMind publishes GeoLite2 twice a week (Tuesday and Friday). With a weekly refresh the database is at most a few days behind, which is plenty for filtering by country, and it stays far below the daily download limit of a free MaxMind account.

If the download fails (for example a wrong license key), CPM shows MaxMind's answer and still keeps the account ID and key you entered. The license key field is always empty when you open the form; its grey text shows whether a key is stored. Leave it empty to keep the stored key.

Fail2ban runs on the host and writes the ban file itself. In Docker, use the bind mount `./file_server:/file_server` so fail2ban can write to `file_server/.cpm-plugins/fail2ban/banned-ips` next to your compose file.

## Your own Caddy build

- **All-in-one image**: change the list with `CADDY_PLUGINS` in the `build.args` of `docker-compose.yml` and run `docker compose up -d --build`. An empty value gives plain Caddy without plugins. The build commands are hidden in this image, because the plugins are already built in.
- **Caddy on the host**: the **Activate & configure** tab of **Options > Plugins** shows ready-to-use `xcaddy` commands per plugin (under **Command line**) and a script that builds Caddy with all plugins. Your original Caddy is kept and can be restored.

## Plugin reference

Fields marked *optional* may stay empty. Durations are written like `30s`, `15m`, `12h`. Secret fields are never shown again after saving; leave them empty to keep the stored value.

### Plausible Analytics

Add the site in Plausible, enable the plugin and switch it on per host. Static files (css, js, images, fonts) and error responses are not counted.

| Field | Default | Notes |
|---|---|---|
| Plausible URL | `https://plausible.io` | Keep the default for Plausible's cloud service. If you host Plausible yourself, enter its internal address with port, the same as the destination of its proxy host, for example `http://172.17.0.1:8000`. With the public domain all visitors can get the IP and country of your server. The plugin rejects names without a dot, such as `http://plausible:8000`. `/api/event` is added automatically |
| Site domain | *optional* | Empty: each host reports as its first domain. Filled in: all hosts report to this site |

### Umami Analytics

Add the website in Umami, copy its website ID, enable the plugin and switch it on per host. Only page loads are counted: GET requests whose `Accept` header includes `text/html`. API polling, health checks and static files are skipped. Of those page loads, only URLs without extension, `.htm`, `.html` or `.php` are sent.

| Field | Default | Notes |
|---|---|---|
| Umami URL | required | If you host Umami yourself, enter its internal address with port, the same as the destination of its proxy host, for example `http://172.17.0.1:3000`. With the public domain all visitors can get the IP and country of your server. `/api/send` is added automatically |
| Default website ID | | Used for hosts not listed under **Websites per domain** |
| Websites per domain | *optional* | One mapping per line: `example.com <id>` |
| Visitor IP header | *optional* | Incoming header with the real visitor IP when another proxy sits in front of Caddy, for example `CF-Connecting-IP` behind Cloudflare |
| Client IP header | *optional* | Extra header sent to Umami with the visitor IP, alongside `X-Forwarded-For`. Use `X-Real-IP` when Umami has `CLIENT_IP_HEADER` set to that name |
| Device detection | on | Estimates mobile, tablet or desktop from browser headers. Server-side tracking has no screen size otherwise |

Every host that uses Umami needs a website ID, either from the list or the default.

### Dynamic DNS

Keeps your DNS records on your current public IP. The credentials come from the chosen DNS plugin: fill that plugin in (for Cloudflare: **Settings > Certificates**). It does not need to be enabled, but it must be in your Caddy build.

| Field | Default | Notes |
|---|---|---|
| DNS provider | `cloudflare` | Any of the DNS plugins below |
| Domains | required | Per zone the zone and its subdomains, `@` is the zone itself: `example.com @ www; example.net home` |
| Check interval | `30m` | |
| IP versions | `ipv4 ipv6` | Or only `ipv4` / `ipv6` |

### DNS providers

Each one lets Caddy request certificates through the DNS provider (see [DNS plugins](#dns-plugins) below), for all hosts or only for the hosts you choose.

| Plugin | Fields | Where to get them |
|---|---|---|
| Cloudflare DNS | API token | Token with *Zone:DNS:Edit* and *Zone:Zone:Read*. Same value as on **Settings > Certificates** |
| DuckDNS | Token | Top of the duckdns.org page after logging in |
| DigitalOcean DNS | API token | Personal access token with read and write access to Domains |
| Hetzner DNS | API token | Hetzner Console, read and write |
| OVH DNS | Endpoint (`ovh-eu`), application key, application secret, consumer key | Token page of your region, for example `eu.api.ovh.com/createToken`, with GET, POST, PUT and DELETE on `/domain/zone/*` |
| GoDaddy DNS | API key, API secret | Production key at developer.godaddy.com; GoDaddy limits API access to some accounts |
| Google Cloud DNS | Project ID, service account key (*optional*) | Service account with the *DNS Administrator* role; upload its JSON key. Without a key the server's default credentials are used |
| Namecheap DNS | Username, API key, client IP (*optional*), API endpoint | Enable API access and whitelist the server's public IP. Use the sandbox endpoint to test |
| Amazon Route 53 | Access key ID, secret access key, region (*optional*), hosted zone ID (*optional*) | IAM user that may change the zone records. On EC2 with an instance role, leave both keys empty |
| TransIP DNS | Login name, private key | Key pair under **Account > API** in the TransIP panel; upload the private key |

### Coraza WAF

Start with **DetectionOnly**, check the Caddy log for false positives, then switch to **On**.

| Field | Default | Notes |
|---|---|---|
| Mode | `On` | `DetectionOnly` only logs attacks |
| OWASP Core Rule Set | ticked | Built into the plugin |
| Extra rules | plugin folder, `*.conf` | Upload your own `.conf` files, or a custom path such as `/etc/caddy/coraza/*.conf` |

### Fail2ban

Install fail2ban on the Caddy server, copy `caddy-banfile.conf` from the [plugin repository](https://github.com/Javex/caddy-fail2ban) to `/etc/fail2ban/action.d/` and add `action = caddy-banfile` to your jails. Banned visitors get a dropped connection.

| Field | Default | Notes |
|---|---|---|
| Ban file | plugin folder, `banned-ips` | See [Plugin files](#plugin-files) for the Docker bind mount |

### GeoIP (MaxMind)

Visitors from a denied country get a `403`. On redirect hosts the redirect takes precedence. See [GeoIP database from MaxMind](#geoip-database-from-maxmind) for the download.

| Field | Default | Notes |
|---|---|---|
| MaxMind account ID | *optional* | Needed for the download |
| MaxMind license key | *optional* | Needed for the download |
| Database | `GeoLite2-Country` | Or `GeoLite2-City` |
| Path to database | plugin folder | Filled in by **Download now**, or upload/pick a `.mmdb` |
| Only allow these countries | *optional* | ISO codes, for example `NL BE` |
| Deny these countries | *optional* | For example `RU CN`; `UNK` is an unknown country |

Fill in at least one of the two country fields.

### CrowdSec bouncer

Create a bouncer key with `cscli bouncers add caddy`.

| Field | Default | Notes |
|---|---|---|
| LAPI URL | `http://127.0.0.1:8080` | CrowdSec Local API |
| Bouncer API key | required | |
| Ticker interval | `15s` | How often decisions are fetched |

### Rate limit

| Field | Default | Notes |
|---|---|---|
| Max. requests | `100` | Per visitor IP per window |
| Window | `1m` | For example `10s`, `1m`, `1h` |

### Caddy Defender

| Field | Default | Notes |
|---|---|---|
| Action | `block` | `block` (403), `garbage` (nonsense), `drop` (close connection), `tarpit` (very slow) |
| IP lists | `aws azurepubliccloud deepseek gcloud githubcopilot openai` | Names from the plugin or your own CIDR ranges |

### Spamhaus DROP

Caddy fetches the lists when the config loads; if a list cannot be reached, the config fails to load. Blocked visitors get a dropped connection. The plugin looks at the IP of the direct connection, so behind a proxy such as Cloudflare it blocks nothing.

| Field | Default | Notes |
|---|---|---|
| IPv4 list | ticked | Spamhaus DROP v4 (JSON) |
| IPv6 list | ticked | Spamhaus DROP v6 (JSON); tick at least one list |
| Refresh interval | `24h` | Spamhaus asks not to fetch more than once an hour |

### Cloudflare trusted proxies

Only needed when your domains go through Cloudflare (orange cloud). The Cloudflare IP list is fetched automatically.

| Field | Default | Notes |
|---|---|---|
| Refresh list every | `12h` | |

### WebDAV

WebDAV has no login of its own: protect the host with an access list.

| Field | Default | Notes |
|---|---|---|
| Folder | plugin folder | All hosts share `.cpm-plugins/webdav`. With a custom path, `{host}` becomes the domain, so every host gets its own folder |
| Path | `/webdav` | WebDAV is served under this path of the host |

### Cache

The backend decides with `Cache-Control` headers what may be cached; the TTL is the default. The build needs both modules from the command line.

| Field | Default | Notes |
|---|---|---|
| Default TTL | `120s` | How long a response is kept |

## DNS plugins

A DNS plugin lets Caddy prove it owns a domain through your DNS provider. That is the only way to get wildcard certificates such as `*.example.com`.

Each DNS plugin has an **Apply to all hosts** switch:

- **On**: Caddy requests **all** certificates through this provider, except for hosts with their own provider. Only one DNS plugin can have this on. You can still enable other DNS plugins, but only per host: their switch is locked until you turn it off for the first one.
- **Off**: only hosts that choose this provider under **DNS provider for certificates** in their **Plugins** tab use it. Any number of DNS plugins can be used this way.

For example, with most domains at Cloudflare and a few at TransIP: enable **Cloudflare DNS** with the switch on, enable **TransIP DNS** with the switch off, and choose TransIP on the hosts with a TransIP domain.

> Every domain must be in a zone its provider can edit. A host has one DNS provider, so do not combine domains from different providers in one host.

The choice of a host is not used when it has a custom certificate, serves HTTP only, or while dry-run is on. The catch-all domain always uses the provider for all hosts.

For the Cloudflare steps, see [Catch-all 404 page with Cloudflare](using-cpm.md#catch-all-404-page-with-cloudflare). For wildcard hosts you only need steps 2 to 4.

---

[Back to overview](README.md) | Previous: [Using CPM](using-cpm.md) | Next: [Security](security.md)
