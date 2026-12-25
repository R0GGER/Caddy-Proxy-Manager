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

The CPM login stays in place, so visitors need both the SSO login and a CPM account.

## Checklist

- [ ] Ports `8080`, `2019` and `9514` are not reachable from the internet. CPM is only reachable from outside through a VPN or SSO.
- [ ] `CPM_LOG_ALLOW` is set to the IP of Caddy when port `9514` is reachable from other machines (for example `CPM_LOG_ALLOW=192.168.1.10`).
- [ ] Every user has a strong password. Only give the administrator role to people who need to manage users or the Caddy connection.
- [ ] Accounts that only need to open protected sites have **May log in to CPM** switched off.
- [ ] The `/data` volume is backed up and only readable by you. It contains the database, the login secret and API tokens of plugins.
- [ ] **Dry-run** is off in production, so visitors get real certificates.
- [ ] Use the upstream scheme **https:// (self-signed)** only for services you trust on your own network.

## Good to know

- Passwords are stored hashed (bcrypt). Logins stay valid for 7 days. A new password, also one set by an administrator or with `cpm reset-password`, ends every login made with the old one.
- Every login page is protected against guessing. After 10 failed logins within 15 minutes, an IP address is blocked on that login page for a while. After 20 failed logins for one account within 15 minutes (a user, or the shared password of an access rule), that account is blocked from every address, also with the right password. A block ends once enough failures are older than the window. Failed logins are written to the log of CPM, including the IP address.
- Change these numbers on **Settings > Login protection**. Addresses and ranges under **Never block** (for example your LAN, or `private_ranges`) are never blocked and do not count, so you can still log in while an account is blocked. CPM only believes the forwarded visitor address (`X-Forwarded-For`) when the request comes from a proxy on a private or loopback address, such as Caddy, for this list and for counting failed logins per IP. A device on your LAN that reaches port `8080` directly can still pose as another address, so keep the per-account limit in place.
- API tokens of plugins are also visible in the generated Caddyfile and in **Audit Logs**, so treat every CPM user as trusted.
- Every CPM user can manage hosts, files, header sets, snippets and plugins. Administrators also manage users, groups, access rules and the settings that control Caddy, the data folder and the login protection: **General Settings**, **Storage**, **Login protection**, **Mail**, **Caddyfile** and **Export / Import**.
- Other fields, such as plugin settings and redirect targets, are written as plain values: they cannot add directives to the Caddyfile. CPM refuses a plugin setting with a line break.
- Site icons are downloaded by CPM. An icon URL on your own network works, but a site on the internet cannot redirect CPM to an internal address, and link-local addresses such as `169.254.169.254` are always refused.
- **Extra config** of a host and snippets are raw Caddy config, so a user can still make Caddy serve any folder it can read, such as `/data`. Only give CPM accounts to people you would trust with the administrator role; use accounts with **May log in to CPM** switched off for people who only open protected sites.
- If you put CPM itself behind a reverse proxy with HTTPS, make sure it sends `X-Forwarded-Proto: https`, so CPM marks its cookies as secure.

## Access rules

[Access rules](using-cpm.md#access-rules) protect hosts with a login, IP lists or both:

- Caddy checks every request with CPM through `forward_auth` at the **Access address**. Caddy must reach port `8080` for that, but the port itself stays closed to the internet: visitors only see the login page through the protected domain, below `/.cpm-access/`.
- Logins are kept in a signed cookie per domain (`cpm_access`, HttpOnly, SameSite Lax, secure over HTTPS). It is separate from the CPM login, so a session on a protected site gives no access to CPM.
- The login page has the same protection against guessing as the CPM login, see [Good to know](#good-to-know).
- Caddy removes `X-CPM-User`, `X-CPM-Email` and `X-CPM-Groups` from visitor requests before the check, so the upstream can trust them.
- IP checks use the client IP as Caddy sees it. Behind Cloudflare or another proxy, set `trusted_proxies` in the global options, or every visitor gets the IP of the proxy.
- The checks run before `handle` blocks from snippets or advanced config, so those cannot skip them. Directives that Caddy runs earlier, such as `redir` in advanced config, do run first.
- Users with **May log in to CPM** switched off can log in to protected sites only, not to CPM.

---

[Back to overview](README.md) | Previous: [Plugins](plugins.md) | Next: [Troubleshooting](troubleshooting.md)
