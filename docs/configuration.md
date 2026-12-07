# Configuration

Most settings live in the web UI under **Settings > Global**. Environment variables are only needed for the start-up and for first-time defaults.

## Environment variables

| Variable | Default | What it does |
|---|---|---|
| `CPM_PORT` | `8080` | Port of the web UI |
| `CPM_DATA_DIR` | `./data` (`/data` in Docker) | Where the database, secret key and logs are stored |
| `CPM_CADDY_ADMIN_URL` | none | First Caddy Admin URL (change it later in the UI) |
| `CPM_SECRET` | generated | Key for login cookies. Saved in `secret.key` when generated |
| `CPM_LOG_LISTEN` | `:9514` | Address where CPM receives logs from Caddy |
| `CPM_LOG_ALLOW` | anyone | IPs or networks allowed to send logs, comma-separated (for example `192.168.1.10,10.0.0.0/8`) |
| `CPM_CONFIG_MODE` | `file` in the all-in-one image, otherwise `memory` | First storage mode: `memory` or `file` (**File + load**) |
| `CPM_CONFIG_DIR` | none | Folder where CPM writes the Caddyfile |
| `CPM_CADDY_CONFIG_DIR` | same as above | The same folder as Caddy sees it (only when paths differ) |
| `CPM_LOG_ADDRESS` | none | First value for **Logs to Caddy Proxy Manager** |
| `CPM_ADMIN_LISTEN` | `0.0.0.0:2019` | First value for **Admin listen (in Caddy)** |
| `CPM_ACCESS_ADDRESS` | `127.0.0.1:8080` in the all-in-one image, otherwise none | First value for **Access address (CPM for Caddy)**: where Caddy reaches the web UI of CPM to check the logins of [access rules](using-cpm.md#access-rules) |
| `CPM_CADDY_RUN` | none | Command to start Caddy (all-in-one image only) |
| `CPM_CADDY_DATA_DIR` | `$XDG_DATA_HOME/caddy`, else `/data/caddy` | Caddy's data folder as CPM sees it, for the [Certificates](using-cpm.md#certificates) page. The all-in-one image finds it on its own. With Caddy on the host, mount its data folder (usually `/var/lib/caddy/.local/share/caddy`) into CPM with write access and point this variable at it |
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

Use **File + load**. **Memory** is only for Caddy on another machine, which is [not recommended](installation.md#which-setup-fits-you). The **Test** button checks that CPM can write the files and Caddy can read them.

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

## Settings > Global

| Section | Options |
|---|---|
| **Caddy connection** | **Caddy Admin URL**, **Admin listen (in Caddy)** |
| **Certificates** | **ACME email address**, **Dry-run (no real certificates)**, **Cloudflare API token** |
| **Interface** | **Primary color** (a color per menu item, or one fixed color for every page: blue, azure, indigo, purple, pink, red, orange, yellow, lime, green, teal, cyan or inverted), **Show favicons**, **Show Help menu**, **Check up/down status of hosts**, **Check interval (seconds)** |
| **Logging** | **Logs to Caddy Proxy Manager** (for example `cpm:9514`), **Minimum log level**, **Access address (CPM for Caddy)** (for example `cpm:8080`, needed for [access rules](using-cpm.md#access-rules) with a login) |
| **Configuration storage** | **File + load** (recommended) or **Memory**, folders, **File server root** |
| **Login protection** | **Failed logins per IP** (default 10), **Failed logins per account** (default 20), **Window (minutes)** (default 15), **Never block** (IP addresses and ranges that are never blocked). See [Security](security.md#good-to-know) |

Custom certificates are uploaded on the **Certificates** page, not here; see [Certificates](using-cpm.md#certificates).

Tip: turn on **Dry-run** while testing. Caddy then uses its own test certificates, so you do not hit Let's Encrypt limits. Turn it off for real use.

## Settings > Caddyfile

- **Import Caddyfile**: paste an existing Caddyfile. **Merge** adds and updates items, **Replace** deletes all hosts, headers and snippets first.
- **Extra global options**: extra lines for the global `{ }` block, for example `servers { trusted_proxies static private_ranges }`.
- **Current Caddyfile**: a read-only preview of what CPM generates.

---

[Back to overview](README.md) | Previous: [Installation](installation.md) | Next: [Using CPM](using-cpm.md)
