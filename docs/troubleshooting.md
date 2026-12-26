# Troubleshooting

## The badge says "Caddy offline"

- Check the **Caddy Admin URL** on **Settings > General Settings** and click **Test**.
- With `cpm-app`, do not use `localhost`: that is the CPM container itself. Use the IP of the host, for example `http://192.168.1.10:2019`.
- Make sure Caddy listens on the network: `admin 0.0.0.0:2019` in the global options of the Caddyfile.

## My change was not saved

Caddy rejected the new config. The message shows the line and the reason. Common causes:

- A typo in a header set, snippet or **Advanced** config.
- A plugin is enabled that is not in your Caddy build. See [Plugins](plugins.md).

## After a Caddy restart all my sites are gone

You use **Memory** storage. Click **Re-apply**, or switch to **File + load** on **Settings > Storage** so Caddy keeps its config after a restart.

## "Permission denied" when saving with File + load

CPM cannot write to the config folder. With `cpm-app`, CPM runs as user id `65532`. Run the permission commands from [Installation](installation.md#2b-app-only-caddy-on-the-host), then click **Test** under **Configuration storage**.

## No certificate, or a certificate warning

- Check that the domain points to your server and ports `80` and `443` are forwarded.
- Check that **Dry-run** is off. In dry-run mode Caddy uses test certificates.
- Wildcard domains (`*.example.com`) need a DNS plugin such as **Cloudflare DNS**. See [the Cloudflare steps](using-cpm.md#catch-all-404-page-with-cloudflare).
- Still a "Caddy Local Authority" certificate after switching to a real one? Restart Caddy once.

## The source dot is red, but the site works

The up/down check runs from inside your network. Without hairpin NAT on your router, your own public domain cannot be reached from inside. Add a local DNS entry for the domain, or ignore the source dot.

## The destination dot is red

CPM cannot reach the service. With `cpm-app`, `localhost` points to the CPM container. Use an IP address that the container can reach.

## The Logs page is empty

- Set **Logs to Caddy Proxy Manager** on **Settings > General Settings**, for example `192.168.1.20:9514` (or `cpm:9514` in the same Docker network).
- Port `9514` must be reachable from Caddy. When it is published as `127.0.0.1:9514:9514`, Caddy must run on the host itself and the log address must be `127.0.0.1:9514`.
- Look for `refused` in the log of CPM (`docker logs cpm`). It shows the address CPM refused. If that is your Caddy, add it to `CPM_LOG_ALLOW`. By default only loopback and private networks may send logs, so a public or Tailscale address must be added.

## The Files button says CPM cannot reach the folder

With `cpm-app`, mount the file server root into the CPM container as well, for example `/file_server:/file_server`, and give user id `65532` write access. Or copy files with `docker cp`.

## The file list ignores the default layout or items per page

- These options only work when **Directory listing (browse)** is on and the folder has no index file.
- They are defaults for a folder URL without a query. A link that already has `?layout=` or `?limit=`, for example a bookmark made after switching, keeps its own values.
- With **Disable canonical URIs** on, a folder URL without a trailing `/` (`/photos` instead of `/photos/`) gets the Caddy defaults.

## The gallery or wiki does not show

- **Directory listing (browse)** must be on. With browse off, the template setting is ignored.
- A folder with an index file (`index.html`, `index.txt` or what you set in **Index files**) shows that file instead.
- Saving says CPM cannot reach the file server root: with `cpm-app`, mount the file server root into the CPM container, see [Templates](using-cpm.md#templates-photo-gallery-and-markdown-wiki).
- After an upgrade of CPM, reload the page with `Ctrl+F5` once.

## A new wiki page is missing from the sidebar or search

The page list is cached for 5 minutes per browser tab. Wait, or open the wiki in a new tab.

## A hidden file is still listed

Check the spelling in **Hide**: names are case sensitive. A name with a `/` is a full path on the Caddy server, for example `/file_server/photos/private`, not a name that matches in every folder.

## I forgot my password

There is no reset link. Ask another administrator to set a new password under **Permissions > Users**.

Forgot the password of the only administrator? Reset it from the command line of the Docker host. CPM can keep running.

All-in-one image (`cpm`):

```bash
docker exec cpm /usr/bin/cpm reset-password admin@example.com
```

App-only image (`cpm-app`):

```bash
docker exec cpm /cpm reset-password admin@example.com
```

- CPM generates a new password and prints it. Log in with it and change it under **Permissions > Users**.
- To choose the password yourself, add it after the email address: `... reset-password admin@example.com 'MyNewPassword'`. It must follow the password rules under [Settings > Mail](configuration.md#mail-and-passwords): at least 12 characters by default. Note that it ends up in your shell history.
- Forgot the email address too? Run the command without an email address to list the administrators: `docker exec cpm /usr/bin/cpm reset-password`.
- Use the name of your container instead of `cpm` if it differs (`docker ps` shows it).

---

[Back to overview](README.md) | Previous: [Security](security.md)
