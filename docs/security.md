# Security

A short checklist to keep your setup safe.

## Ports

| Port | Used for | Open to the internet? |
|---|---|---|
| `80`, `443` | Your websites | Yes |
| `8080` | CPM web UI | **No.** Use it on your LAN, through a VPN, or behind single sign-on such as [TinyAuth](https://tinyauth.app). The login page of [access rules](#access-rules) does not need it: Caddy forwards only `/.cpm-access/` of a protected domain to CPM internally |
| `2019` | Caddy Admin API | **Never.** It has no password: anyone who reaches it controls Caddy |
| `9514` | Logs from Caddy to CPM | **Never.** Keep it on your LAN or Docker network |

Do not port-forward `2019`, also not when Caddy uses `admin 0.0.0.0:2019`.

### CPM behind single sign-on

To reach CPM from outside without a VPN, put it behind an SSO such as TinyAuth, Authelia or Authentik:

1. Add a proxy host for CPM, for example `cpm.example.com` to `http://<cpm-ip>:8080`.
2. Protect it with the forward auth of your SSO, for example with a snippet on that proxy host.
3. Keep port `8080` itself closed to the internet. Only the proxy host on `443` is public.

The CPM login stays in place, so visitors need both the SSO login and an administrator account of CPM.

## Checklist

- [ ] Ports `8080`, `2019` and `9514` are not reachable from the internet. CPM is only reachable from outside through a VPN or SSO.
- [ ] Port `9514` is only published on the host itself (`127.0.0.1:9514:9514`) when Caddy runs there. If other machines can reach it, `CPM_LOG_ALLOW` is set to the IP of Caddy (for example `CPM_LOG_ALLOW=192.168.1.10`).
- [ ] Every user has a strong password. Only give the administrator role to people who need to manage CPM: administrators can change everything.
- [ ] Accounts that only need to open protected sites are not administrators.
- [ ] The `/data` volume is backed up and only readable by you. It contains the database, the login secret and API tokens of plugins.
- [ ] **Dry-run** is off in production, so visitors get real certificates.
- [ ] Use the upstream scheme **https:// (self-signed)** only for services you trust on your own network.

## Good to know

- Passwords are stored hashed (bcrypt). Logins stay valid for 7 days. A new password, also one set by an administrator or with `cpm reset-password`, ends every login made with the old one. It also withdraws open invitation and reset links, just like a new email address or role.
- **Log out** only removes the cookie from the current browser. To end every login of a user, for example after losing a device, choose **Revoke sessions** in the menu of that user under **Permissions > Users**, or **Log out everywhere** in the user menu for your own account. This works from the next request; a connection that is already open, such as a websocket or a download, continues. It does not block the user: whoever knows the password can log in again, so change the password when it may have leaked. Logins with the shared password of an access rule do not belong to a user; change that password to end them.
- Every login page is protected against guessing. After 10 failed logins within 15 minutes, an IP address is blocked on that login page for a while. After 20 failed logins for one account within 15 minutes (a user, or the shared password of an access rule), that account is blocked from every address, also with the right password. A block ends once enough failures are older than the window. Failed logins are written to the log of CPM, including the IP address.
- Change these numbers on **Settings > Login protection**. Addresses and ranges under **Never block** (for example your LAN, or `private_ranges`) are never blocked and do not count, so you can still log in while an account is blocked. CPM only believes the forwarded visitor address (`X-Forwarded-For`) when the request comes from a proxy on a private or loopback address, such as Caddy, for this list and for counting failed logins per IP. It takes the last public address in that header, because visitors can put made-up addresses in front. When CPM itself is behind Cloudflare, that is the address of the Cloudflare server, so visitors of the CPM login can share a counter; the login pages of protected hosts always count the visitor as Caddy sees it. A device on your LAN that reaches port `8080` directly can still pose as another address, so keep the per-account limit in place.
- API tokens of plugins are also visible in the generated Caddyfile and in **Audit Logs**, so every administrator can read them.
- Only administrators can log in to CPM, and they manage everything. Other users can only log in to hosts with an [access rule](#access-rules) that allows them, directly or through a group. On the CPM login they see that they have no access, but only after entering the right password, so the page does not reveal which accounts exist.
- **Updating from a version with the switch "May log in to CPM"**: that switch is gone. Users who are not administrators lose access to CPM right away, also when they are logged in. Make someone who has to keep managing hosts an administrator under **Permissions > Users**. Logins on protected sites keep working.
- Other fields, such as plugin settings and redirect targets, are written as plain values: they cannot add directives to the Caddyfile. CPM refuses a plugin setting with a line break.
- When Caddy refuses a config while loading it, CPM puts the previous files back, so Caddy still starts after a restart. Your change stays saved with a warning: correct it, or it is tried again with the next change.
- The log port accepts at most 32 connections per address and only access logs of hosts that exist. That limits abuse, but does not replace `CPM_LOG_ALLOW`.
- Without `CPM_LOG_ALLOW`, the log port only accepts loopback and private networks. Docker can hide the real sender: with Docker Desktop, for example, outside traffic can arrive from a private gateway address and pass this check. So do not rely on it alone, and keep the port closed to the internet.
- Site icons are downloaded by CPM. An icon URL on your own network works, but a site on the internet cannot redirect CPM to an internal address, and link-local addresses such as `169.254.169.254` are always refused.
- **Extra config** of a host and snippets are raw Caddy config, so an administrator can make Caddy serve any folder it can read, such as `/data`. Only give the administrator role to people you trust with that.
- If you put CPM itself behind a reverse proxy with HTTPS, make sure it sends `X-Forwarded-Proto: https`, so CPM marks its cookies as secure.

## Access rules

[Access rules](using-cpm.md#access-rules) protect hosts with a login, IP lists or both:

- Caddy checks every request with CPM through `forward_auth` at the **Access address**. Caddy must reach port `8080` for that, but the port itself stays closed to the internet: visitors only see the login page through the protected domain, below `/.cpm-access/`.
- Logins are kept in a signed cookie per domain (`cpm_access`, HttpOnly, SameSite Lax, secure over HTTPS). It is separate from the CPM login, so a session on a protected site gives no access to CPM.
- The login page has the same protection against guessing as the CPM login, see [Good to know](#good-to-know).
- Caddy removes `X-CPM-User`, `X-CPM-Email` and `X-CPM-Groups` from visitor requests before the check, so the upstream can trust them.
- IP checks use the client IP as Caddy sees it. Behind Cloudflare or another proxy, set `trusted_proxies` in the global options, or every visitor gets the IP of the proxy. Always add `trusted_proxies_strict` next to it: without it Caddy believes the first address in `X-Forwarded-For`, which visitors can make up to pass an IP list. The plugin **Cloudflare trusted proxies** sets both.
- The checks run before `handle` blocks from snippets or advanced config, so those cannot skip them. Directives that Caddy runs earlier, such as `redir` in advanced config, do run first.
- Users who are not administrators can log in to protected sites only, not to CPM. A host without an access rule is open to everyone.

---

[Back to overview](README.md) | Previous: [Plugins](plugins.md) | Next: [Troubleshooting](troubleshooting.md)
