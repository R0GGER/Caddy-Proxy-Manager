# Caddy Proxy Manager

Caddy Proxy Manager (CPM) is a proxy manager for homelabs - similar to NGINX Proxy Manager, but for [Caddy](https://caddyserver.com). Manage reverse proxies, redirects, file servers, headers, snippets, plugins, and users through a web UI.

CPM talks to Caddy via the **Admin API**, stores everything in SQLite, and generates a Caddyfile that it pushes to Caddy.

![Caddy Proxy Manager](screenshots/01_proxy_hosts.png)

[More screenshots](screenshots/)

## Quick start

| Image | What’s inside | When to use |
|---|---|---|
| `ghcr.io/r0gger/cpm:latest` | CPM + Caddy (all-in-one) | Default. Simplest setup. |
| `ghcr.io/r0gger/cpm-app:latest` | CPM only | Caddy already runs via systemd or another container. |

**All-in-one** - open `http://<host>:8080` and create the admin account:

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

**App only** - set `CPM_CADDY_ADMIN_URL` to the host IP (not `localhost`) and mount `/etc/caddy`:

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

```bash
docker compose up -d
```

## Documentation

Full guides in [`docs/`](docs/README.md):

- [Installation](docs/installation.md)
- [Configuration](docs/configuration.md)
- [Using CPM](docs/using-cpm.md)
- [Plugins](docs/plugins.md)
- [Security](docs/security.md)
- [Troubleshooting](docs/troubleshooting.md)

## License

MIT - see [LICENSE](LICENSE). Bundled components keep their own licenses (Caddy Apache-2.0, Tabler/CodeMirror MIT).
