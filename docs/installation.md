# Installation

## 1. Pick an image

| Image | What's inside | Use it when |
|---|---|---|
| `ghcr.io/r0gger/cpm:latest` | **All-in-one**: CPM and Caddy in one container, all plugins built in | You start fresh. This is the easiest option. |
| `ghcr.io/r0gger/cpm-app:latest` | **App only**: CPM without Caddy | Caddy already runs on the host (systemd) or in another container |

## 2a. All-in-one

Save this as `docker-compose.yml` and start it with `docker compose up -d`:

```yaml
services:
  cpm:
    image: ghcr.io/r0gger/cpm:latest
    container_name: cpm
    restart: unless-stopped
    ports:
      - "80:80"
      - "443:443"
      - "443:443/udp"
      - "8080:8080"
    volumes:
      - cpm_data:/data          # Caddy certs (/data/caddy) and CPM (/data/cpm)
      - caddy_config:/config    # Caddy autosave.json
      - caddy_etc:/etc/caddy    # Caddyfile + cpm/ import files
      - file_server:/file_server  # File Servers: one folder per host (root is set on Settings > Storage)
volumes:
  cpm_data:
  caddy_config:
  caddy_etc:
  file_server:
```

Or without Compose:

```bash
docker run -d --name cpm --restart unless-stopped \
  -p 80:80 -p 443:443 -p 443:443/udp -p 8080:8080 \
  -v cpm_data:/data -v caddy_config:/config -v caddy_etc:/etc/caddy -v file_server:/file_server \
  ghcr.io/r0gger/cpm:latest
```

Everything is preset: the Admin URL is `http://localhost:2019`, storage is **File + load** in `/etc/caddy`, and logs work out of the box.

| Volume | Contains |
|---|---|
| `/data` | CPM database, secret key, logs and Caddy certificates. **Back this up.** |
| `/config` | Caddy `autosave.json` |
| `/etc/caddy` | The generated Caddyfile |
| `/file_server` | Files for your **File Servers** |

## 2b. App only (Caddy on the host)

1. Make sure Caddy's Admin API listens on the network. Minimal `/etc/caddy/Caddyfile`:

   ```
   {
   	admin 0.0.0.0:2019
   }
   ```

2. Give CPM (user id `65532`) write access to `/etc/caddy`:

   ```bash
   sudo chgrp -R caddy /etc/caddy
   sudo chmod 2775 /etc/caddy
   sudo apt install acl                      # if setfacl is missing
   sudo setfacl -m u:65532:rwx /etc/caddy
   ```

3. Save this as `docker-compose.app.yml`, set `CPM_CADDY_ADMIN_URL` to the **IP of the host** (not `localhost`, that is the container itself), then start it with `docker compose -f docker-compose.app.yml up -d`:

   ```yaml
   services:
     cpm:
       image: ghcr.io/r0gger/cpm-app:latest
       container_name: cpm
       restart: unless-stopped
       ports:
         - "8080:8080"
         - "127.0.0.1:9514:9514"   # logs from Caddy on this host; log address: 127.0.0.1:9514
       environment:
         CPM_CADDY_ADMIN_URL: "http://192.168.1.10:2019"   # IP of the host itself
         CPM_LOG_LISTEN: ":9514"
       volumes:
         - cpm_data:/data
         - /etc/caddy:/etc/caddy
         # File Servers: Caddy on the host serves the files from the root set on
         # Settings > Storage (default /file_server). Mount it here too so CPM can create
         # the folder of each host (it needs write access, CPM runs as uid 65532).
         # - /file_server:/file_server

   volumes:
     cpm_data:
   ```

> !! Never expose port `2019` to the internet. The Admin API has no password.

## 2c. Without Docker

```bash
go build -o cpm ./cmd/cpm
CPM_DATA_DIR=./data CPM_CADDY_ADMIN_URL=http://localhost:2019 ./cpm
```

## Which setup fits you?

Pick one of these. CPM and Caddy run on the same machine, so CPM can save the config as files and Caddy keeps it after a restart. If you are not sure, use **Everything in one container**.

| Situation | Image | Config dir | Admin URL |
|---|---|---|---|
| Everything in one container (recommended) | `cpm` | `/etc/caddy` | `http://localhost:2019` |
| Caddy on the host, CPM in Docker | `cpm-app` | `/etc/caddy` (bind mount) | `http://<host-ip>:2019` |
| Both in Docker | `cpm-app` | shared volume on `/etc/caddy` | `http://caddy:2019` |
| Both on the host | binary | `/etc/caddy` | `http://localhost:2019` |

**Caddy on another machine is not recommended.** It works with `cpm-app` in **Memory** mode and the remote Admin URL, but:

- The Admin API has no password. Anyone who can reach port `2019` can change your Caddy config, and that port now has to be open on your network.
- CPM cannot write the config files. After a Caddy restart, Caddy is empty until you click **Re-apply**.

Only use it if you cannot run CPM on the Caddy machine, and limit port `2019` to the IP of CPM with a firewall.

## 3. First login

1. Open `http://<host>:8080`.
2. Fill in name, email, password (at least 8 characters) and language. This first account is an administrator.
3. You land on **Settings > General Settings**. Check that the badge says **Caddy online**.
4. Fill in the **ACME email address** and save. You are ready to add your first proxy host.

## Upgrading

Get the new version and recreate the container. Your data stays as long as you keep the `/data` volume.

```bash
docker compose pull && docker compose up -d     # when you use image: ghcr.io/r0gger/...
docker compose up -d --build                    # when you build from source (default docker-compose.yml)
```

**Updating from SCPM (the old name of CPM)**: CPM no longer reads `SCPM_*` variables or `scpm.db`. Before you start the new version, stop the container, rename the variables to `CPM_*` with the same values, and rename `scpm.db` to `cpm.db` in the data folder, together with `scpm.db-wal` and `scpm.db-shm` if they exist. Otherwise CPM starts with an empty database.

**Updating from a version that accepted logs from anyone**: without `CPM_LOG_ALLOW`, CPM now only accepts logs from loopback and private networks. Does Caddy send its logs from a public or Tailscale address (`100.64.0.0/10`)? Then set `CPM_LOG_ALLOW` to that address, otherwise the **Logs** page stays empty. Your sites keep working either way.

If you also change the port in your compose file to `127.0.0.1:9514:9514`, set **Logs to Caddy Proxy Manager** on **Settings > General Settings** to `127.0.0.1:9514`. This only works when Caddy runs on the host itself.

---

[Back to overview](README.md) | Next: [Configuration](configuration.md)
