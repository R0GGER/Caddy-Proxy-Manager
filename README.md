# Caddy Proxy Manager

Caddy Proxy Manager (CPM) is a proxy manager for homelabs — similar to NGINX Proxy Manager, but for [Caddy](https://caddyserver.com). Manage reverse proxies, redirects, file servers, headers, snippets, plugins, and users through a web UI.

CPM talks to Caddy via the **Admin API**, stores everything in SQLite, and generates a Caddyfile that it pushes to Caddy.

## Quick start

| Image | What’s inside | When to use |
|---|---|---|
| `ghcr.io/r0gger/cpm:latest` | CPM + Caddy (all-in-one) | Default. Simplest setup. |
| `ghcr.io/r0gger/cpm-app:latest` | CPM only | Caddy already runs via systemd or another container. |

**All-in-one** — open `http://<host>:8080` and create the admin account:

```bash
docker compose up -d
```

**App only** — set `CPM_CADDY_ADMIN_URL` to the host IP (not `localhost`) and mount `/etc/caddy`:

```bash
docker compose -f docker-compose.app.yml up -d
```

## Documentation

Full guides live in [`docs/`](docs/README.md):

- [Installation](docs/installation.md)
- [Configuration](docs/configuration.md)
- [Using CPM](docs/using-cpm.md)
- [Plugins](docs/plugins.md)
- [Security](docs/security.md)
- [Troubleshooting](docs/troubleshooting.md)

## License

MIT — see [LICENSE](LICENSE). Bundled components keep their own licenses (Caddy Apache-2.0, Tabler/CodeMirror MIT).
