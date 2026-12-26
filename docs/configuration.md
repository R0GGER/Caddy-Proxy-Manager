# Configuration

Most settings live in the web UI under **Settings**. Environment variables are only needed for the start-up and for first-time defaults.

## Environment variables

| Variable | Default | What it does |
|---|---|---|
| `CPM_PORT` | `8080` | Port of the web UI |
| `CPM_DATA_DIR` | `./data` (`/data` in Docker) | Where the database, secret key and logs are stored |
| `CPM_CADDY_ADMIN_URL` | none | First Caddy Admin URL (change it later in the UI) |
| `CPM_SECRET` | generated | Key for login cookies. Saved in `secret.key` when generated |
| `CPM_LOG_LISTEN` | `:9514` | Address where CPM receives logs from Caddy |
| `CPM_LOG_ALLOW` | `private_ranges` | IPs or networks allowed to send logs, comma-separated (for example `192.168.1.10,10.0.0.0/8`). `private_ranges` stands for loopback and all private networks, and can be combined: `private_ranges,203.0.113.5`. Your own list replaces the default |
| `CPM_CONFIG_MODE` | `file` in the all-in-one image, otherwise `memory` | First storage mode: `memory` or `file` (**File + load**) |
| `CPM_CONFIG_DIR` | none | Folder where CPM writes the Caddyfile |
| `CPM_CADDY_CONFIG_DIR` | same as above | The same folder as Caddy sees it (only when paths differ) |
| `CPM_LOG_ADDRESS` | none | First value for **Logs to Caddy Proxy Manager** |
| `CPM_ADMIN_LISTEN` | `0.0.0.0:2019` | First value for **Admin listen (in Caddy)** |
| `CPM_ACCESS_ADDRESS` | `127.0.0.1:8080` in the all-in-one image, otherwise none | First value for **Access address (CPM for Caddy)**: where Caddy reaches the web UI of CPM to check the logins of [access rules](using-cpm.md#access-rules) |
| `CPM_CADDY_RUN` | none | Command to start Caddy (all-in-one image only) |
| `CPM_CADDY_DATA_DIR` | `$XDG_DATA_HOME/caddy`, else `/data/caddy` | Caddy's data folder as CPM sees it, for the [Certificates](using-cpm.md#certificates) page. The all-in-one image finds it on its own. With Caddy on the host, mount its data folder (usually `/var/lib/caddy/.local/share/caddy`) into CPM with write access and point this variable at it |
| `CPM_TURNSTILE` | none | Set to `off` to ignore the [Cloudflare Turnstile](#cloudflare-turnstile) settings, for example after a wrong key locked you out. The settings stay saved |
| `CPM_DRY_RUN` | none | `on` or `off` sets **Dry-run (no real certificates)** on **Settings > Certificates** at every start. Changes in the UI last until the next restart. Leave it empty to keep the UI setting |
| `GOMEMLIMIT` | none | Optional soft memory limit for CPM and Caddy, for example `300MiB`. See [Memory limit](#memory-limit-gomemlimit) |

### Memory limit (`GOMEMLIMIT`)

CPM and Caddy are both written in Go. `GOMEMLIMIT` is a standard Go setting, not a CPM option: it is a soft memory limit for the Go runtime. Below the limit nothing changes. Close to the limit, Go cleans up memory more often and gives unused memory back to the system sooner.

```yaml
services:
  cpm:
    environment:
      GOMEMLIMIT: "300MiB"
```

In the all-in-one image CPM starts Caddy, and Caddy inherits the environment. The limit applies **to each process separately**: CPM and Caddy each get 300 MiB, so the container can still use more than 300 MiB in total.

Benefits:

- **Lower memory after a peak.** After a busy moment (several video streams, many connections at once) Go normally keeps the freed memory for a while. With a limit it is given back sooner.
- **Fewer surprises on small machines.** It helps on a Raspberry Pi, a small VM or an LXC container with little RAM.
- **Nothing breaks.** It is a soft limit. Go never stops or crashes because of it, unlike a hard Docker limit (`mem_limit`), which kills the container when it is reached.

Limits:

- **It cannot free memory that is in use.** If Caddy really needs more than the limit, it keeps using more. It then spends extra CPU on cleaning up (Go caps this at about half the CPU time).
- **Check what is in use first.** The Caddy Admin API shows it from inside the container:
  ```bash
  docker exec cpm wget -qO- http://127.0.0.1:2019/debug/vars | grep -o '"HeapInuse":[0-9]*\|"HeapIdle":[0-9]*'
  ```

  `HeapIdle` high and `HeapInuse` low: a limit helps. `HeapInuse` close to or above the limit: raise the limit or reduce what uses the memory, and look at `docker stats cpm` for extra CPU use.
- **Per-host plugins add up.** A plugin set to *Per host* runs once for every host that uses it. **Caddy Defender** loads its IP ranges for each host, and the cloud lists (`aws`, `azurepubliccloud`, `gcloud`) are large. With dozens of hosts this can take several hundred MB. Use Defender only on public hosts, or keep just the small lists (`openai deepseek githubcopilot`).

Pick a limit well above the normal `HeapInuse`, for example 1.5 to 2 times as much. The setting is optional; without it Go manages memory on its own, which is fine for most setups.

## Configuration storage

The database in `/data` always holds everything. When CPM starts, it loads the config into Caddy again, so recreating the container is safe.

The storage mode only matters when **Caddy restarts on its own** while CPM keeps running:

| Mode | What CPM does | After a Caddy-only restart |
|---|---|---|
| **File + load** (recommended) | Also writes the Caddyfile to disk | Caddy reads the same files, even without CPM |
| **Memory** | Sends the config to Caddy only | Caddy is empty until you click **Re-apply** (or Caddy runs with `--resume`) |

Choose the mode on **Settings > Storage**. Use **File + load**. **Memory** is only for Caddy on another machine, which is [not recommended](installation.md#which-setup-fits-you). The **Test** button checks that CPM can write the files and Caddy can read them.

### Memory mode: start Caddy with `--resume`

With **File + load** you do not need this. In **Memory** mode, Caddy saves every config it gets from CPM in `autosave.json`. Start Caddy with `--resume` to load that file after a restart, so you do not have to click **Re-apply**.

Caddy on the host (systemd, Debian or Ubuntu package):

```bash
sudo systemctl edit caddy
```

```ini
[Service]
ExecStart=
ExecStart=/usr/bin/caddy run --environ --resume --config /etc/caddy/Caddyfile
```

Caddy in Docker:

```yaml
services:
  caddy:
    image: caddy:2-alpine
    command: caddy run --resume --config /etc/caddy/Caddyfile --adapter caddyfile
    volumes:
      - caddy_config:/config   # autosave.json is stored here
      - caddy_data:/data
```

`--config` is only used the very first time, when there is no `autosave.json` yet. In Docker, keep the `/config` volume, or `--resume` has nothing to load after the container is recreated.

## Settings

**Settings** opens with a menu on the left. Each item is its own page with its own **Save** button, and saving one page leaves the others as they are. Only administrators can log in to CPM, so only they can open these pages, see [Security](security.md#good-to-know).

| Menu item | Options |
|---|---|
| **General Settings** | **Caddy Admin URL** (with a **Test** button), **Admin listen (in Caddy)**, **Logs to Caddy Proxy Manager** (for example `cpm:9514`) with the **Minimum log level**, **Access address (CPM for Caddy)** (for example `cpm:8080`, needed for [access rules](using-cpm.md#access-rules) with a login) |
| **Certificates** | **ACME email address**, **Dry-run (no real certificates)**, **Cloudflare API token** |
| **Interface** | **Primary color** (a color per menu item, or one fixed color for every page: blue, azure, indigo, purple, pink, red, orange, yellow, lime, green, teal, cyan or inverted), **Logo background**, **Show Help menu**, **Show favicons**, **Check up/down status of hosts**, **Check interval (seconds)**, **Status display** (a bar at the edge of the row, or dots at source and destination) |
| **Login protection** | **Failed logins per IP** (default 10), **Failed logins per account** (default 20), **Window (minutes)** (default 15), **Never block** (IP addresses and ranges that are never blocked). See [Security](security.md#good-to-know). Optional: **Cloudflare Turnstile** with **Site key** and **Secret key**, see [Cloudflare Turnstile](#cloudflare-turnstile) |
| **Storage** | **File + load** (recommended) or **Memory**, the folders, **File server root**, and under **Files on disk** the files CPM wrote. See [Configuration storage](#configuration-storage) |
| **Mail** | The SMTP server for invitations and password reset links, and the rules for passwords. See [Mail and passwords](#mail-and-passwords) |
| **Export / Import** | See [Export and import](#settings--export--import) |
| **Caddyfile** | See [Settings > Caddyfile](#settings--caddyfile) |

**Settings > Certificates** only holds the ACME settings. Certificates themselves are listed and uploaded on the **Certificates** page in the main menu; see [Certificates](using-cpm.md#certificates).

Tip: turn on **Dry-run** while testing. Caddy then uses its own test certificates, so you do not hit Let's Encrypt limits. Turn it off for real use.

### Cloudflare Turnstile

[Turnstile](https://developers.cloudflare.com/turnstile/) is a free check from Cloudflare that stops bots without puzzles for real visitors. It is optional. Once it is on, every login page asks for it before the password is checked:

- the CPM login (`/login`);
- the login of every [access rule](using-cpm.md#access-rules) with a password or CPM users.

The first-time setup page (`/setup`) never asks for it. Your domains do not need to use Cloudflare DNS or its proxy.

**Set it up**

1. In the Cloudflare dashboard, open **Turnstile** and click **Add widget**.
2. Give it a name and add **every hostname** a login page is shown on: the domain of the CPM web UI (for example `cpm.example.com`) and every host with an access rule with a login. A hostname also covers its subdomains. A login page on a hostname that is missing shows an error instead of the check.
3. Choose the widget mode **Managed** (recommended) and create the widget.
4. Copy the **Site key** and the **Secret key** to **Settings > Login protection > Cloudflare Turnstile**.
5. Turn on **Use Turnstile on the login pages**, solve the **Test** check below the keys and click **Save**.

CPM only switches Turnstile on, or changes its keys while it is on, after the test check succeeds with these keys. A wrong secret key, a site key from another widget or a widget without the hostname of the CPM web UI is reported right away, so you cannot lock yourself out with one save. The test runs on the CPM web UI only: check the login page of a protected host yourself after adding its hostname. The secret key is never shown again. Leave it empty to keep it, or tick **Remove secret key**.

**How it works**

- The check comes after the [login limits](security.md#good-to-know): a missing or failed check counts as a failed login.
- Addresses under **Never block** (for example `private_ranges`) skip the check and do not see it.
- If CPM cannot reach Cloudflare (`challenges.cloudflare.com`, time-out 5 seconds), the login is refused and the visitor sees that the security check is not available. Logins from **Never block** addresses keep working.
- The login pages load the Turnstile script from `challenges.cloudflare.com`. If you set your own `Content-Security-Policy` header on these hosts, allow `https://challenges.cloudflare.com` for `script-src` and `frame-src`.
- An [export](#settings--export--import) holds the site key. The secret key is only in it with **Include secrets**. If a file without secrets comes from an installation with another widget, the import keeps the existing Turnstile settings.

**Locked out?**

Log in from an address under **Never block**, or start CPM with `CPM_TURNSTILE=off`:

```yaml
services:
  cpm:
    environment:
      CPM_TURNSTILE: "off"
```

The login pages then work without Turnstile and the settings page shows that it is switched off. Fix the keys, remove the variable and restart CPM.

### Mail and passwords

**Settings > Mail** has two parts: the SMTP server CPM sends mail through, and the rules for the passwords of users.

**SMTP server**

| Field | Meaning |
|---|---|
| **SMTP server**, **Security**, **Port** | The mail server. **STARTTLS** (port 587), **TLS** (port 465) or **None** (port 25). An empty port uses the usual port of the chosen security |
| **Username**, **Password** | Optional. Without a username CPM sends without logging in, which is what a relay on your own network usually expects (for example Postfix, or the SMTP relay of Microsoft 365 or Google Workspace that trusts your IP address). With a username CPM logs in with AUTH PLAIN; that needs **STARTTLS** or **TLS** |
| **Sender address**, **Sender name** | The `From` of every mail |
| **CPM address for links** | The address users open CPM on, for example `https://cpm.example.com`. Invitation links point to it, and it is required for **Forgot password?** on the CPM login, so a forged `Host` header can never put another domain in a reset mail. Empty takes the address in the browser of the administrator who creates the invitation |

**Send test mail** sends a mail to your own address with the values in the form, also before you save them. The password is never shown again: leave it empty to keep it, or tick **Remove the stored password**. An [export](#settings--export--import) holds the mail settings; the password is only in it with **Include secrets**.

**Passwords**

| Field | Meaning |
|---|---|
| **Users may change their password** | Users can change their password on the protected sites they log in to. Administrators can always change their own password, with **Change password** in the user menu of CPM |
| **"Forgot password?" on the login pages** | See below. Needs the SMTP server, the sender address and the CPM address for links |
| **Minimum length** | At least 12 characters (default 12, at most 72: longer passwords cannot be stored) |
| **Require complex passwords** | An upper case letter, a lower case letter, a digit and a special character |

The rules apply whenever a user password is set: at the first-time setup, in **Users**, under **Change password**, through an invitation link and through a reset link. Existing passwords stay valid until they are changed. The shared password of an [access rule](using-cpm.md#access-rules) is not a user password and keeps its own minimum of 8 characters. `cpm reset-password` follows the rules too.

**Inviting users**

When you add a user under **Permissions > Users**, choose under **Password**:

- **Set a password**: you type the password, and the invitation contains it.
- **Invitation link**: the user gets a link, valid for 7 days, to choose a password. Until then the account cannot log in.

Tick **Send the invitation by mail** to mail it right away. After saving, the dialog shows the invitation text with **Copy** (to the clipboard) and **WhatsApp** (opens WhatsApp with the text filled in), so you can also hand it over yourself. The text tells the user that the account is for the websites shared with them. It does not name those websites, so add the addresses yourself.

The **Invite** button (paper plane) in the list of users creates a new invitation link for an existing user, for example when the first one expired. Earlier links stop working; the current password keeps working until the user picks a new one.

Administrators are never invited, just as they cannot use **Forgot password?**. A new administrator always gets a password from you, without invitation text or mail; the list has no **Invite** button for administrators, and links made before a user became administrator stop working.

**Forgot password?**

With the switch on, the CPM login and the login of every access rule with **CPM users** show **Forgot password?**. The user enters an email address and gets a link, valid for 1 hour, to choose a new password. The link opens on the same domain as the login: CPM itself, or the protected host.

- **Administrators cannot reset their password this way.** Use **Change password**, another administrator, or [`cpm reset-password`](troubleshooting.md).
- The answer is the same whether the address exists, belongs to an administrator or not, so the form does not reveal accounts. The mail is sent in the background for the same reason.
- Every request counts towards the [login limits](security.md#good-to-know) and needs the [Turnstile](#cloudflare-turnstile) check when that is on.
- A link works once. Setting a new password ends the sessions on protected hosts, and makes all other links of that user stop working.

## Settings > Export / Import

Administrators can move the whole CPM configuration to another installation, or keep a copy of it.

- **Download export** saves one JSON file with the settings, header sets, snippets, plugins, hosts, access rules, users, groups and certificates.
- Secrets are left out by default: password hashes, private keys of certificates, API tokens and the other passwords and keys of plugins, Turnstile and mail.
- Tick **Include secrets** to add them, together with the generated Caddyfile (which contains the tokens of plugins). The file name then starts with `cpm-export-secrets-`. Store this file in a safe place.
- Free text is always exported as it is: header sets, snippets, extra configuration of hosts, global options and HTML pages. CPM cannot recognize passwords or tokens in there, so check it before you share a file.
- **Import configuration** loads such a file (up to 20 MB). **Merge** updates or adds the items from the file and keeps the rest. **Replace** also deletes everything that is not in the file.
- The connection to Caddy (Caddy Admin URL and storage) is never changed by an import, and your own account always stays, with its password and administrator role.
- **Only import files you trust.** A file can change the whole configuration and add administrators.
- When a file adds an administrator, makes an existing user administrator or replaces the password of another administrator, CPM first shows these accounts and imports nothing. To continue, choose the file again, tick **Give these accounts administrator access** and import. On a new server this happens for every administrator in the file except yourself.
- An import is refused when no administrator would be left. Items that refer to something unknown, such as a plugin this CPM does not have, are skipped and listed after the import.

**Importing a file without secrets**

Secrets that already exist in this installation stay as they are, with **Merge** and with **Replace**. **Replace** still deletes items that are not in the file, including their secrets. What is missing is listed after the import:

| Item | What happens without its secret |
|---|---|
| Plugin | Switched off when it cannot work without the secret. **A security plugin such as CrowdSec does not protect your hosts until you fill in the key and switch it on again** |
| Certificate | An existing certificate with the same name stays unchanged. A new one is not imported; hosts that use it get an automatic certificate |
| User | A new user has no password and cannot log in until you set one or, for users who are not administrators, send an invitation |
| Access rule with a password | Nobody can log in with a new rule until you set its password |
| Turnstile, mail server | Do not work until you fill in the secret key or the password |

If the file comes from another installation, also check the secrets that were kept: they may belong to a different account than the user name or address in the file.

An export without secrets is not a full backup. To restore CPM on a new server, use an export with secrets or a copy of the database in `/data`.

Files of version 3 cannot be imported into an older CPM. Older files still work.

## Settings > Caddyfile

- **Import Caddyfile**: paste an existing Caddyfile. **Merge** adds and updates items, **Replace** deletes all hosts, headers and snippets first.
- **Extra global options**: extra lines for the global `{ }` block, for example `servers { trusted_proxies static private_ranges }`.
- **Current Caddyfile**: a read-only preview of what CPM generates.

---

[Back to overview](README.md) | Previous: [Installation](installation.md) | Next: [Using CPM](using-cpm.md)
