# Using CPM

Every save is checked by Caddy and applied right away. If Caddy rejects it, nothing is saved and you see the reason.

## Proxy Hosts

Forward a domain to a service on your network, for example `jellyfin.example.com` to `192.168.1.20:8096`.

| Field | What to enter |
|---|---|
| **Source (domain names)** | One or more domains, separated by commas. Wildcards like `*.example.com` need a DNS plugin ([Cloudflare steps](#catch-all-404-page-with-cloudflare), steps 2 to 4) |
| **Scheme** | `auto` (recommended), `https` only, or `http` only (no certificate) |
| **Upstream scheme** | How Caddy talks to your service: `http://`, `https://`, or `https:// (self-signed)` for services with their own untrusted certificate |
| **Destination** | IP or host name with port, for example `192.168.1.20:8096` |
| **Advanced** | Extra Caddy lines for this host, for example `basic_auth { ... }` |

The **Headers**, **Snippets** and **Plugins** tabs let you switch extras on or off for this host, and the **Badge** tab gives the host a label in the host list (see [Badges](#badges)). A disabled host shows a 503 page.

## Redirect Hosts

Send visitors from one domain to another, or block a domain with an error code.

| Code | Use it for |
|---|---|
| 301 / 308 | Permanent move (308 keeps the request method) |
| 302 / 303 / 307 | Temporary move |
| 403 / 404 / 410 / 503 | No redirect: return this error instead |

Turn on **Keep path and query** to send `old.com/page?x=1` to `new.com/page?x=1`.

## File Servers

Serve a static website or a download folder.

- Each host serves one **Folder** below the **File server root** on **Settings > Storage** (default `/file_server`). An empty folder means the first domain is used, for example `/file_server/files.example.com`.
- A folder that contains an index file (by default `index.html` or `index.txt`) is always shown as a web page. **Directory listing (browse)** only affects folders without an index file: when it is on they show a file list, when it is off they return 404 Not Found.
- The **Options** tab of the file server dialog sets the Caddy `file_server` options of the host. Empty fields keep the Caddy defaults.
  - **Hide**: files and folders that are never served or listed, such as `.git` or `*.env`. A name without `/` matches in every folder.
  - **Index files**: the files shown as the page of a folder, in order. Empty means `index.html index.txt`.
  - **Disable canonical URIs**: stops the redirects that add a `/` to folder URLs and remove it from file URLs.
  - **Directory listing** settings only apply when browse is on: **Reveal symlinks**, **Sort by** and **Order**, **Default layout** (list, or grid with image thumbnails), **Items per page**, and **Maximum entries per folder** (the rest of a larger folder is never listed).
  - Default layout and items per page are only defaults: visitors can still switch the layout and page through the list. They apply to folder URLs without a query that end in `/`.
- Click **Files** to manage files in the browser: upload (up to 2 GB, optionally extract `.zip` files), download (folders as zip), create folders and delete.
- Deleting a file server host keeps the files.

### Templates: photo gallery and Markdown wiki

A template replaces the Caddy file list with a page made for one kind of content. Pick it under **Template** on the main tab of the file server dialog. The choice only appears when **Directory listing (browse)** is on.

| Template | Shows |
|---|---|
| **Default (Caddy listing)** | The normal Caddy file list |
| **Photo gallery** | Photos and short videos in a grid, with a full-screen viewer |
| **Markdown wiki** | `.md` files as web pages, with a sidebar, search and table of contents |

Good to know for both templates:

- A template applies to every folder of the host without an index file. A folder with an `index.html` still shows that page.
- Only page loads in a browser get the template. Files themselves are served as before, so direct links, downloads and video seeking keep working, and scripts that read the folder as JSON get the normal listing.
- CPM writes the template files to `.cpm-assets` in the **File server root** and Caddy serves them under `/.cpm/` on the host. So the URL path `/.cpm/` is taken on template hosts, and `.cpm-assets` cannot be used as a folder name.
- With the all-in-one image this works out of the box. With `cpm-app` (Caddy elsewhere), mount the file server root into the CPM container as well, the same as for the **Files** button. If CPM cannot reach it, saving shows an error and nothing changes.
- The pages follow the language and the light or dark mode of the visitor's browser.
- Hide, sort and items per page from the **Options** tab still apply. Hidden files do not show up in the gallery or the wiki either.

#### Photo gallery

```
/file_server/photos/
  holiday-2026/
    beach.jpg
    sunset.jpg
    drone.mp4
  family/
  notes.pdf
```

- Subfolders are listed first, then the photos and videos of the folder in a grid. Other files, such as `notes.pdf`, are listed under **Other files**.
- Photos: `jpg`, `jpeg`, `png`, `gif`, `webp`, `avif`, `bmp` and `svg`. Videos: `mp4`, `webm`, `m4v` and `mov`. Keep videos short: the gallery is not a media player.
- Click a photo to open the viewer. Use the arrow keys or swipe to go to the previous or next photo, `Esc` (or swipe down) to close.
- **Slideshow** plays the photos and videos of the folder, every 2 to 30 seconds. In the viewer it starts at the open photo. A video plays to the end before the next item. The space bar starts and pauses the slideshow.
- **Info** (or `i`) shows name, size, date and dimensions, and for photos with EXIF data also the date taken, camera, lens, exposure and GPS location.
- **Download** saves the original file.
- The address bar keeps the open photo (`#file=beach.jpg`), so you can share a link to one photo.
- Photos load in full size: there are no thumbnails. Large folders of camera photos can be slow on a phone connection.

#### Markdown wiki

```
/file_server/docs/
  README.md              start page of the site
  01-installation.md
  02-configuration.md
  guides/
    index.md             start page of the folder
    networking.md
```

- **Start page**: a folder shows its `README.md`, `index.md` or `home.md` (also `.markdown`). Without one you get a list of the pages and subfolders.
- **Sidebar**: all pages of the host. In each folder the start page comes first (as **Overview**), then the other pages by file name, then the subfolders. Numbers sort as numbers, so put `01-`, `02-` in front of file names to choose the order.
- **Page titles**: the first `# heading` of a page, or `title:` in front matter:

  ```markdown
  ---
  title: Installing CPM
  ---
  ```

- **Links**: use normal relative Markdown links between pages, for example to `guides/networking.md` from the start page. Images work the same way, for example from an `images` folder next to the page.
- **Markdown**: GitHub style, with tables, task lists, code blocks with syntax highlighting, and HTML such as `<details>` and `<kbd>`. Scripts and other unsafe HTML are removed.
- **Table of contents**: pages with two or more `##`/`###` headings get a list on the right. Hover a heading for its `#` link.
- **Search** (or press `/`): finds page titles and text in pages. The first search fetches all pages once (up to 500) and keeps them for 5 minutes. Click a result to jump to the matching text.
- **Print / PDF** prints the page without the menus. Choose **Save as PDF** as the printer for a PDF. **Markdown** downloads the source file of the page.
- The sidebar and search are cached for 5 minutes per browser tab. Open a new tab to see a new page right away.

## Sorting and separators

The **Proxy Hosts**, **Redirect Hosts** and **File Servers** pages have a sort menu in the filter bar. CPM remembers your choice per list and per user, so it comes back in every browser.

- **By domain** (default) groups hosts by their main domain, for example all `*.example.com` hosts under one `example.com` heading. Within a group the main domain comes first, then the subdomains. The first domain of a host decides its group. IP addresses and names such as `localhost` are listed under **Other**.
- **Alphabetical** lists the hosts by their domains from A to Z.
- **By type** (File Servers only) shows the file servers with **Browse** (directory listing) first, then those without.
- **Custom order** lets you order the list yourself, like the firewall rules in pfSense. Drag a row by the grip icon in front of the domain. Click **Add separator** above the list to add a labelled, coloured row that splits the list into sections (pick one of the theme colours or any other colour in the colour picker); drag it like a host and use its menu to rename or delete it. The custom order and separators are shared by all users.

Clicking a column header still sorts the table on that column for the moment; group headings and separators are hidden while you do. Click the header until the arrow disappears to go back. You can't drag rows while a filter or column sort is active.

The order of the list has no effect on the Caddyfile.

The view options (the multi-select checkbox icon, the filter menus, the sort menu and the **Up/down** switch) sit on a second row below the search box. Click the sliders icon next to the host count to hide that row; the search box and the host count stay. Click the icon again to show them. Filters you picked stay active while hidden, and **Clear filters** stays visible. The choice is remembered per list in this browser.

## Badges

A badge is a small label on the source link of a host in the host list, so you can spot hosts at a glance. Open a proxy host, redirect host or file server and go to the **Badge** tab. Pick a type:

| Type | What you see |
|---|---|
| **Text** | A short label (at most 20 characters) in a colour of your choice. **Light background** shows the text in that colour on a pale background. Empty text means no badge |
| **Dot** | A coloured dot, optionally pulsing. The text becomes its tooltip |
| **Icon** | A [Tabler icon](https://tabler.io/icons) in a colour of your choice. Click one of the suggested icons or type the name of any Tabler icon, for example `star-filled` or `shield-check`. The suggestions are filled (solid) icons, which are easier to see at this size; many icons have a filled version with `-filled` after the name. The text becomes its tooltip |

**Position** puts the badge at the top right of the domain or right after it. The badge of the host comes first, followed by the badges of the header sets and then the snippets that are active on the host. Badges have no effect on the Caddyfile.

## Changing many hosts at once

On the **Proxy Hosts**, **Redirect Hosts** and **File Servers** pages, multi-select is off by default. Click the checkbox icon at the left of the filter bar to show checkboxes in front of the rows, then select hosts. The checkbox in the header selects all rows that match the current filter, and Shift-click selects a range. A bar with the actions appears above the table:

- **Enable** / **Disable** switches all selected hosts on or off.
- **Headers / Snippets / Plugins** opens a dialog. Choose **Apply** or **Remove**, then check the header sets, snippets, plugins and access rules to change. Items you don't check stay as they are on every host. Removing an item that applies to all hosts excludes it for the selected hosts, and applying it again removes that exclusion.

Each action is checked by Caddy and applied as one change, with one entry in the [Audit Logs](#audit-logs-history-and-rollback).

Click the icon again (now crossed out) to hide the checkboxes. Your browser remembers this per list.

## Certificates

The **Certificates** page in the main menu lists every certificate with its domains, issuer, expiry date and the hosts that use it:

- **Automatic**: certificates Caddy obtained itself (Let's Encrypt, ZeroSSL, or the local CA in Dry-run mode). CPM reads them from Caddy's data folder; see [`CPM_CADDY_DATA_DIR`](configuration.md#environment-variables).
- **Uploaded**: certificates you uploaded yourself.

The status is **Active**, **Expiring soon** (the last third of the lifetime, at most 30 days), **Expired** or **Not in use**. Caddy renews its own certificates automatically before they expire.

### Unused certificates and cleanup

Valid automatic certificates that no host uses are left out of the list. Click **Not in use** to see them. They are leftovers, for example of a removed host, or of the 404 catch-all of older CPM versions (see [Error Pages](#error-pages)). Expired certificates are always listed under **Expired**, whether a host uses them or not; **Used by** shows which hosts still rely on one.

An automatic certificate counts as in use only when an **enabled HTTPS host without an uploaded certificate** has its domain, or when it is the **Catch-all domain** of the default site (see [Error Pages](#error-pages)). So the certificate of a host that is disabled, set to `http` only, or switched to an uploaded certificate also shows up under **Not in use**. The same goes for a certificate that was replaced: when another certificate for the same domain expires later, Caddy serves that one. A typical case is the **Caddy Local CA** certificates left over from Dry-run mode, once Let's Encrypt has issued the real ones. Hosts themselves are never deleted, only certificate files in Caddy's storage.

| Cleanup | What it removes |
|---|---|
| **Automatic**, a minute after CPM starts and then every 6 hours | Automatic certificates that no host uses **and** that have expired, including leftovers from before this feature |
| **Delete all** under **Not in use** | The valid automatic certificates that no host uses, so exactly what that list shows. Expired ones can be deleted right away from the row menu under **Expired** |

Good to know:

- Uploaded certificates are never removed by a cleanup, even when no host uses them. Delete those yourself from the row menu.
- If you enable a host again after its certificate was removed, Caddy simply requests a new one. With Let's Encrypt that counts towards its rate limits.
- Caddy also cleans its storage by itself, but only long after a certificate has expired.

| Action | What it does |
|---|---|
| **Renew** | Deletes the current certificate and lets Caddy request a new one right away. Only for automatic certificates that a host uses. Don't do this too often, because Let's Encrypt has rate limits |
| **Delete** | Removes an automatic certificate from Caddy's storage. If a host still uses it, Caddy requests a new one right away. You can only delete a custom certificate once no host uses it |
| **Upload certificate** | Adds a custom certificate: the certificate, the intermediate CA (optional) and the private key, all in PEM format. You can paste them or choose a file. A full chain in the certificate field works too |
| **Edit / replace** | Uploads a newer version of a custom certificate. Leave the private key empty to keep the current key |

To **Renew** or **Delete** several certificates at once, switch on multi-select with the checkbox icon at the left of the filter bar, select them and use the bar above the table. Certificates the action doesn't apply to are skipped, for example uploaded certificates when renewing, or uploaded certificates that a host still uses when deleting. All automatic certificates that are in use are renewed together.

To use a custom certificate, open the host and choose it under **SSL certificate**. The certificate must be valid for all domains of the host; wildcards like `*.example.com` count. Caddy then serves that certificate and does not request one for the host. CPM writes the files to `cpm-certs/` next to the Caddyfile, so custom certificates need **File + load** storage.

## Headers and Snippets

Reusable pieces of Caddy config, found under **Options**.

- **Headers**: sets of HTTP headers, for example security headers.
- **Snippets**: any Caddy config, for example `basic_auth` or `encode`.
- **Apply to all hosts**: adds it to every host automatically. You can still switch it off for a single host.
- **Default templates**: ready-made sets you activate with one click, such as `sec_headers`, `compression`, `block_ai_bots`, `block_exploits` and `cloudflare_headers`.
- `block_exploits` returns 403 for common attacks in the URL and headers (path traversal, SQL injection, XSS, Log4Shell, command injection, probes for `.env`, `.git` and backup files, scanner User-Agents). It does not inspect request bodies, so it is a first filter, not a WAF: use the Coraza WAF or CrowdSec plugin for real protection. It also blocks downloads of `.sql`, `.sqlite` and `.bak` files, so leave it off for file servers that share those.
- Header sets and snippets can show a **Badge** (text, a coloured dot or an icon) next to every host that uses them, so you see at a glance which hosts are protected. See [Badges](#badges) for the types; a host can also have a badge of its own.

## Access rules

Access rules decide who can open a proxy host, redirect host or file server. Manage them under **Permissions > Access rules** (administrators only) and choose them per host on the **Access** tab of the host.

A rule combines:

| Part | What it does |
|---|---|
| **Login** | **No login**, **Username and password** (a CPM account that the rule allows, directly or through a group) or **Password only** (one shared password) |
| **Allow IPs** | Only these addresses get in. One IP or CIDR range per line, for example `192.168.1.0/24`. `private_ranges` covers all private networks. Empty means every IP |
| **Deny IPs** | These addresses always get a `403`, even after a login |
| **Login and allowed IPs** | **Both required**: visitors need an allowed IP and a login. **One is enough**: allowed IPs skip the login and everyone else logs in. **Login only**: only the login counts and **Allow IPs** is not used; **Deny IPs** still blocks |
| **Session length** | How long a login stays valid (1 to 8760 hours, default 24) |
| **Apply to all hosts** | The rule protects every host. Switch it off on the **Access** tab of a host to exclude that host |

How it works:

- The login page is served by CPM on the protected domain itself, below `/.cpm-access/`. Caddy asks CPM through `forward_auth` whether a request may pass, so CPM needs the **Access address** on **Settings > General Settings**. The all-in-one image fills it in itself; with separate containers use for example `cpm:8080`.
- After a login, the upstream receives the headers `X-CPM-User`, `X-CPM-Email` and `X-CPM-Groups`. Caddy removes these headers from visitor requests, so they cannot be faked.
- A host can use several rules. All deny lists and allow lists apply, but at most one rule per host can have a login.
- Changing the shared password, the login type, or the password of a user ends the existing sessions. So does removing a user from the rule or its group, or [revoking the sessions](#users) of a user.
- A rule cannot be deleted while a host uses it, because that would silently open the host.
- Visitors log out at `/.cpm-access/logout` on the protected domain. Other sites can link to it, but not load it unseen.
- Users change their password at `/.cpm-access/password` on the protected domain, unless **Settings > Mail** forbids it. The file server pages (gallery and wiki) show an account menu at the top right with this link and **Log out**. Their session continues with the new password.

**Blacklist**: create a rule with **No login**, put the addresses under **Deny IPs** and switch on **Apply to all hosts**. It blocks those addresses on every host, also on hosts that use another rule with a login.

**Users**: a user who is not an administrator can only log in to proxy hosts, redirect hosts and file servers with an access rule that allows that user, and never to CPM itself. **Groups** under **Permissions > Groups** bundle users, so a rule can allow a whole group at once.

## Error Pages

Under **Options > Error Pages**:

- Edit the built-in **404** and **503** pages, or click **Restore default page**. Choose the language of the default pages.
- **Unknown hosts** decides what visitors see on a domain that points to your server but has no host: **Caddy default**, **404 page**, **No response (444)**, **Redirect** or **Custom HTML**.
- **Also catch HTTPS** also covers HTTPS. Enter a **Catch-all domain** of your own. Use a wildcard like `*.example.com` to avoid certificate warnings (needs a DNS plugin, see the steps below).

### Catch-all 404 page with Cloudflare

Goal: every unknown subdomain, for example `https://typo.example.com`, shows your 404 page with a valid certificate instead of a browser error.

Before you start:

- Your domain (`example.com` in these steps) uses Cloudflare for DNS.
- Ports `80` and `443` of your server are reachable from the internet.
- Your Caddy has the **Cloudflare DNS** plugin. The all-in-one image already has it.

**1. Point all subdomains to your server**

In Cloudflare, open your domain and go to **DNS > Records**. Add a record:

| Type | Name | Content | Proxy status |
|---|---|---|---|
| `A` | `*` | the public IP of your server | **DNS only** (grey cloud) |

Add an `AAAA` record too if your server has IPv6. Records you already have, such as `app.example.com`, keep working: a named record always wins over `*`.

**2. Create an API token**

In Cloudflare, go to **My Profile > API Tokens > Create Token** and pick the template **Edit zone DNS** (or **Create Custom Token**):

| Setting | Value |
|---|---|
| Token name | `Caddy Proxy Manager` |
| Permissions | **DNS: Edit** and **Zone: Read** (under **DNS & Zones**) |
| Zone resources | **Include**, **Specific zone**, `example.com` |

![Cloudflare API token with DNS: Edit and Zone: Read for one specific zone](images/cloudflare-api-token.png)

Click **Continue to summary**, then **Create Token**, and copy the token. Cloudflare shows it only once.

**3. Add the token to CPM**

Go to **Settings > Certificates** and paste the token in **Cloudflare API token**. Fill in the **ACME email address** if it is empty, then click **Save**.

**4. Turn on the Cloudflare DNS plugin**

Go to **Options > Plugins**, open the **Activate & configure** tab, click **Cloudflare DNS**, switch it **On** and save. Caddy now gets its certificates through Cloudflare DNS, which is the only way to get a wildcard certificate.

**5. Set up the catch-all**

Go to **Options > Error Pages**. Under **Unknown hosts**:

1. Choose **404 page**. **Redirect** and **Custom HTML** work as well.
2. Switch on **Also catch HTTPS**.
3. Enter `*.example.com` as **Catch-all domain**.
4. Click **Save**.

**6. Test**

Open `https://something-random.example.com`. You should see the 404 page without a certificate warning. The first time can take a minute while Caddy requests the wildcard certificate. If it does not work, check **Logs** (source **System**) for certificate errors.

Good to know:

- Only one level of subdomains is covered: `typo.example.com` gets a valid certificate, `a.b.example.com` and other domains do not. They still see the 404 page, but after a certificate warning. Caddy never requests certificates for unknown domains.
- CPM versions before 28 November 2026 made Caddy sign a certificate with its local CA for **every** unknown name that reached the HTTPS catch-all, including IP addresses and names that scanners try (`admin`, `actuator`, ...). That left hundreds of certificates in Caddy's storage. The current version no longer does this. The leftovers show up on **Certificates** under **Not in use**: CPM removes the expired ones by itself every 6 hours, and **Delete all** removes them right away. See [Unused certificates and cleanup](#unused-certificates-and-cleanup).
- With **Apply to all hosts** on in the plugin, Caddy requests **all** certificates through Cloudflare, except for hosts with [their own DNS provider](plugins.md#dns-plugins). Every domain on this Caddy must be in a zone the token can edit. Add more zones to the token if needed.
- Testing? Turn on **Dry-run** on **Settings > Certificates** first, so you do not hit Let's Encrypt limits.
- Proxy status **Proxied** (orange cloud) also works, but then Cloudflare shows its own certificate to visitors. In that case set **SSL/TLS** in Cloudflare to **Full (strict)**.

## Audit Logs (history and rollback)

Every config that CPM loads into Caddy is saved here (last 50 versions), with time, user and what changed.

- **Details** shows the changed lines and the full Caddyfile.
- **Load this version** puts an older version back into Caddy. Note: the next change you make is built from the database again.
- **Re-apply** (on the host pages) sends the current config to Caddy again, for example after Caddy was offline.

## Logs

The **Logs** page shows system logs and access logs per host, live.

- First set **Logs to Caddy Proxy Manager** on **Settings > General Settings** (preset in the all-in-one image).
- Filter by source, level and search text, choose the number of lines, or download the result.
- CPM keeps up to 10 MB per source on disk.

## Up/down status

The proxy host list shows whether the source and the destination of each host respond. By default this is a coloured bar at the left edge of the row: it is red when the source or the destination is down, and hovering over it shows the details. Choose **Dots at source and destination** under **Status display** on **Settings > Interface** to get a separate dot in front of the source and the destination instead.

| Colour | Meaning |
|---|---|
| Green | Responds (any 2xx, 3xx or 4xx) |
| Red | Error 5xx, timeout (5 s), or connection/certificate error |
| Grey | Not checked (for example wildcard domains) |

Checks run every 30 seconds by default. On **Settings > Interface** you can change the **Check interval** (10 to 3600 seconds) or switch off **Check up/down status of hosts**; CPM then sends no check requests at all.

## Users

**Permissions** in the main menu opens with a menu on the left with **Users**, **Groups** and **Access rules**. Under **Permissions > Users**:

- Add users with name, email, password and language. Tick the administrator role to let them log in to CPM and manage everything.
- Users without the administrator role cannot log in to CPM. They show up as **Sites only** in the list and can only log in to sites with an [access rule](#access-rules) that allows them. Choose their **Groups** in the same form.
- **Revoke sessions** in the menu of a user ends all logins of that user, in CPM and on every protected site, on all devices. For your own account, use **Log out everywhere** in the user menu at the top right; plain **Log out** only ends the login in the current browser. See [Security](security.md#good-to-know).
- You cannot delete yourself or remove the last administrator.

Every administrator can choose their own **Language** (9 languages) and **Theme** (light, dark or automatic) in the top bar.

---

[Back to overview](README.md) | Previous: [Configuration](configuration.md) | Next: [Plugins](plugins.md)
