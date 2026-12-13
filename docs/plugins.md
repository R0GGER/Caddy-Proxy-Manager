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
| **Cloudflare DNS** | Certificates via Cloudflare DNS, needed for wildcards. Enter the token in the plugin or on **Settings > Certificates** | All hosts |
| **DuckDNS** | Certificates via DuckDNS | All hosts |
| **DigitalOcean DNS** | Certificates via DigitalOcean DNS | All hosts |
| **Hetzner DNS** | Certificates via Hetzner DNS | All hosts |
| **OVH DNS** | Certificates via OVH DNS | All hosts |
| **GoDaddy DNS** | Certificates via GoDaddy DNS | All hosts |
| **Google Cloud DNS** | Certificates via Google Cloud DNS | All hosts |
| **Namecheap DNS** | Certificates via Namecheap DNS | All hosts |
| **Amazon Route 53** | Certificates via Route 53 | All hosts |
| **TransIP DNS** | Certificates via TransIP DNS | All hosts |

Only **one DNS plugin** can be enabled at a time.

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

## Plugin files

Some plugins need files: the GeoIP database, a TransIP or Google Cloud key, Coraza rule files, the WebDAV folder or the fail2ban ban file. Every enabled plugin that uses files gets its own folder in `.cpm-plugins` below the File Server root, for example `/file_server/.cpm-plugins/geoip`. It is part of the `file_server` volume, so the files survive a container update. Caddy never serves this folder to visitors, and no file host can use it.

1. Upload the files on the **Upload** tab of **Options > Plugins**. That tab lists enabled plugins only; to enable a plugin that needs a file (such as GeoIP), upload the file in the plugin's own settings, and it is picked when you save.
2. On the **Activate & configure** tab, every path field offers a choice:
   - **Plugin folder**: pick an uploaded file. For WebDAV, Coraza and Fail2ban CPM uses a fixed location in the folder (the folder itself, all `*.conf` files, and `banned-ips`).
   - **Custom path**: enter any path as Caddy sees it, for example a folder on a NAS for WebDAV. CPM does not create or check that path; in Docker it has to be mounted into the container.

Fields that already had a path before the plugin folder existed stay on **Custom path**.

### GeoIP database from MaxMind

CPM can download the GeoLite2 database itself. Create a free MaxMind account and a license key (MaxMind account page > **Manage License Keys**), enter the account ID and license key in the GeoIP plugin, choose **Country** or **City** and click **Download now**. CPM downloads the `tar.gz`, stores only the `.mmdb` as `GeoLite2-Country.mmdb` (or `GeoLite2-City.mmdb`) in the plugin folder, selects it and reloads Caddy. After that CPM refreshes the database once it is a week old. If you pick another file or a custom path, CPM leaves it alone.

Fail2ban runs on the host and writes the ban file itself. In Docker, use the bind mount `./file_server:/file_server` so fail2ban can write to `file_server/.cpm-plugins/fail2ban/banned-ips` next to your compose file.

## Your own Caddy build

- **All-in-one image**: change the list with `CADDY_PLUGINS` in the `build.args` of `docker-compose.yml` and run `docker compose up -d --build`. An empty value gives plain Caddy without plugins.
- **Caddy on the host**: the **Activate & configure** tab of **Options > Plugins** shows ready-to-use `xcaddy` commands and a script that builds Caddy with all plugins. Your original Caddy is kept and can be restored.

## DNS plugins

A DNS plugin lets Caddy prove it owns a domain through your DNS provider. That is the only way to get wildcard certificates such as `*.example.com`.

> With a DNS plugin on, Caddy requests **all** certificates through that DNS provider. Every domain on this Caddy must be in a zone the token can edit.

For the Cloudflare steps, see [Catch-all 404 page with Cloudflare](using-cpm.md#catch-all-404-page-with-cloudflare). For wildcard hosts you only need steps 2 to 4.

---

[Back to overview](README.md) | Previous: [Using CPM](using-cpm.md) | Next: [Security](security.md)
