# Caddy Proxy Manager

Caddy Proxy Manager is een proxy manager voor homelab-gebruikers, vergelijkbaar met NGINX Proxy Manager, maar dan voor [Caddy](https://caddyserver.com). Je beheert via een eenvoudige webinterface (Go + [Tabler](https://github.com/tabler/tabler)):

- reverse proxy hosts
- redirect hosts
- headers (benoemde header sets)
- snippets (benoemde Caddyfile-fragmenten)
- global instellingen (Caddy Admin URL, ACME-e-mail, Cloudflare)
- plugins (DNS-providers, Dynamic DNS, CrowdSec, rate limit, GeoIP, cache, Caddy Defender en meer)
- users

Caddy Proxy Manager praat met Caddy via de **Caddy Admin API**. Standaard draaien Caddy Proxy Manager en Caddy samen in één container (image `cpm`). Alleen de app, met Caddy via systemd of een aparte container, kan met image `cpm-app` (zie [Installatie per situatie](#installatie-per-situatie)). Alles wordt opgeslagen in een SQLite-database; daaruit genereert Caddy Proxy Manager een Caddyfile die naar Caddy wordt gestuurd. Optioneel schrijft Caddy Proxy Manager die Caddyfile, met importbestanden, ook op schijf (zie [Opslag van de configuratie](#opslag-van-de-configuratie)).

## Snel starten

### Docker (all-in-one)

Gepubliceerde images:

```bash
docker pull ghcr.io/r0gger/cpm:latest      # Caddy Proxy Manager + Caddy
docker pull ghcr.io/r0gger/cpm-app:latest  # alleen Caddy Proxy Manager
```

All-in-one met Compose:

```bash
docker compose up -d
```

Zie [docker-compose.yml](docker-compose.yml). Caddy Proxy Manager en Caddy draaien in één container. De container publiceert `80`, `443`, `443/udp` en `8080`. Open daarna `http://<host>:8080`. Bij de eerste start maak je het beheerdersaccount aan.

Zonder compose, vanaf een lokaal gebouwde image of vanaf GHCR:

```bash
docker build -t cpm .
docker run -d --name cpm --restart unless-stopped \
  -p 80:80 -p 443:443 -p 443:443/udp -p 8080:8080 \
  -v cpm_data:/data -v caddy_config:/config -v caddy_etc:/etc/caddy \
  cpm
# of: ghcr.io/r0gger/cpm:latest
```

Draait Caddy al via systemd of in een aparte container, gebruik dan [docker-compose.app.yml](docker-compose.app.yml) en image `cpm-app` — zie [Installatie per situatie](#installatie-per-situatie).

### Zonder Docker

```bash
go build -o cpm ./cmd/cpm
CPM_DATA_DIR=./data CPM_CADDY_ADMIN_URL=http://localhost:2019 ./cpm
```

### Upgraden vanaf SCPM

Caddy Proxy Manager heette eerder SCPM. Bij het upgraden:

- Staat er in de datamap alleen `scpm.db`, dan hernoemt Caddy Proxy Manager die bij het opstarten naar `cpm.db` (inclusief de `-wal`- en `-shm`-bestanden).
- De oude variabelen (`SCPM_PORT`, `SCPM_CADDY_ADMIN_URL`, enzovoort) werken nog als de nieuwe `CPM_*`-variant niet is gezet.
- [docker-compose.app.yml](docker-compose.app.yml) gebruikt nog het volume `scpm_data`, zodat je data blijft staan. Gebruik je `docker run`, geef dan je bestaande volume mee (`-v scpm_data:/data`).
- De cookies hebben een nieuwe naam, dus iedereen moet één keer opnieuw inloggen.

## Caddy voorbereiden

Caddy luistert standaard alleen op `localhost:2019` voor de Admin API. Als Caddy Proxy Manager in een andere container of op een andere machine draait, moet de Admin API bereikbaar zijn. Minimale Caddyfile:

```
{
	admin 0.0.0.0:2019
}
```

Gebruik je de opslag **Geheugen** (standaard), start Caddy dan met `--resume`. Dan onthoudt Caddy de laatst geladen config na een herstart. Met **Bestand + laden** is dat niet nodig, zie [Opslag van de configuratie](#opslag-van-de-configuratie). Caddy Proxy Manager stuurt bij het opstarten de config ook opnieuw naar Caddy, maar alleen als Caddy Proxy Manager Caddy al eerder heeft beheerd. Een verse installatie overschrijft dus nooit zomaar een bestaande Caddy-config.

> **Let op:** de Caddy Admin API heeft geen authenticatie. Publiceer poort 2019 nooit op internet. Laat hem alleen bereikbaar zijn binnen je LAN of het Docker-netwerk.

Het veld **Admin listen** op de Global-pagina (standaard `0.0.0.0:2019`) wordt als `admin ...` in elke gegenereerde Caddyfile gezet. Zo blijft de Admin API bereikbaar nadat Caddy Proxy Manager een nieuwe config heeft geladen. Maak je dit veld leeg, dan valt Caddy terug op `localhost:2019`, en kan Caddy Proxy Manager Caddy alleen nog bereiken als beide op dezelfde host draaien.

## Configuratie (environment variables)

| Variabele | Standaard | Omschrijving |
|---|---|---|
| `CPM_PORT` | `8080` | Poort van de webinterface |
| `CPM_DATA_DIR` | `./data` (`/data` in Docker) | Map voor `cpm.db`, `secret.key` en `logs/` |
| `CPM_CADDY_ADMIN_URL` | - | Startwaarde voor de Caddy Admin URL. Wordt alleen gebruikt zolang er nog geen URL in de database staat; daarna beheer je hem op de Global-pagina |
| `CPM_SECRET` | automatisch gegenereerd | Sleutel voor sessie-cookies. Zonder deze variabele maakt Caddy Proxy Manager `secret.key` aan in de datamap |
| `CPM_LOG_LISTEN` | `:9514` | TCP-adres waarop Caddy Proxy Manager de logs van Caddy ontvangt (zie [Logs](#logs)) |
| `CPM_LOG_ALLOW` | - (iedereen) | Komma-gescheiden IP-adressen of CIDR's die logs mogen sturen, bijvoorbeeld `192.168.1.10` |
| `CPM_CONFIG_MODE` | - (`memory`) | Startwaarde voor de opslag: `memory` of `file`. Wordt alleen gebruikt zolang er nog niets op de Global-pagina is gekozen |
| `CPM_CONFIG_DIR` | - | Startwaarde voor de map waarin Caddy Proxy Manager de Caddyfile schrijft, bijvoorbeeld `/caddy` |
| `CPM_CADDY_CONFIG_DIR` | - (zelfde als `CPM_CONFIG_DIR`) | Startwaarde voor dezelfde map zoals Caddy hem ziet, bijvoorbeeld `/etc/caddy` |
| `CPM_LOG_ADDRESS` | - | Startwaarde voor **Logs naar Caddy Proxy Manager**, bijvoorbeeld `127.0.0.1:9514`. Wordt alleen gebruikt zolang het veld leeg is |
| `CPM_ADMIN_LISTEN` | - (`0.0.0.0:2019`) | Startwaarde voor **Admin listen**. Wordt alleen gebruikt zolang Caddy Proxy Manager nog nooit een config naar Caddy heeft gestuurd |
| `CPM_CADDY_RUN` | - | Commando waarmee Caddy Proxy Manager zelf Caddy start, bijvoorbeeld `caddy run --config /etc/caddy/Caddyfile --adapter caddyfile` (zie [Alles in één container](#alles-in-één-container)). Leeg: Caddy draait ergens anders |

## Hoe het werkt

1. Bij elke wijziging (opslaan, aan/uit, verwijderen) genereert Caddy Proxy Manager de volledige Caddyfile opnieuw uit de database.
2. De Caddyfile wordt eerst gevalideerd via `POST /adapt`. Weigert Caddy de config, bijvoorbeeld door een syntaxfout of een ontbrekende plugin, dan wordt de wijziging **niet** opgeslagen en zie je de foutmelding van Caddy.
3. Daarna laadt Caddy Proxy Manager de config met `POST /load` (`Content-Type: text/caddyfile`). Bij **Bestand + laden** worden eerst de Caddyfile en de importbestanden geschreven, en krijgt Caddy de hoofd-Caddyfile; de imports leest Caddy zelf van schijf.
4. Elke geladen versie komt in de config-geschiedenis (laatste 50). Op de Global-pagina kun je elke versie bekijken en terugzetten (rollback). Een rollback verandert de database niet: bij de volgende wijziging genereert Caddy Proxy Manager de config weer uit de database.
5. Is Caddy niet bereikbaar, dan wordt de wijziging wel opgeslagen, met een waarschuwing. Gebruik **Re-apply** zodra Caddy weer bereikbaar is. Bestanden op schijf worden in dat geval niet aangepast: er komt alleen door Caddy gevalideerde config op schijf.

Voorbeeld van een gegenereerde Caddyfile:

```
{
	admin 0.0.0.0:2019
	email me@example.com
}

(sec_headers) {
	header {
		Strict-Transport-Security "max-age=31536000; includeSubDomains; preload"
		-Server
	}
}

(compression) {
	encode zstd gzip
}

app.example.com {
	import sec_headers
	import compression
	reverse_proxy 192.168.1.213:3003
}

old.example.com {
	redir https://new.example.com{uri} 301
}
```

## Interface

### Top-menu

* **Dashboard** - overzicht van hosts en redirects, Caddy-status, laatste wijzigingen
* **Hosts**
    * Proxy Hosts
    * Redirect Hosts
* **Options**
    * Headers
    * Snippets
    * Error Pages - HTML van de 404- en 503-pagina, en wat onbekende hosts te zien krijgen
    * Global - Caddy Admin URL, ACME-e-mail, Cloudflare-token, extra global options, preview van de Caddyfile, geschiedenis, **Caddyfile importeren** (samenvoegen of vervangen), **opslag van de configuratie** (Geheugen of Bestand + laden)
* **Plugins**
* **Logs** - systeemlogs van Caddy en access logs per host, live of gepauzeerd (zie [Logs](#logs))
* **Users** (alleen voor beheerders)

### Proxy host (modal met tabs)

- **Reverse Proxy**
  - Source: één of meer (sub)domeinen
  - Scheme: `auto` (automatische HTTPS), `https` of `http`
  - Destination: bijvoorbeeld `192.168.1.213:3003`, met upstream `http://`, `https://` of `https://` self-signed (`tls_insecure_skip_verify`)
  - Status: Enabled / Disabled
- **Headers**: header sets per host aan/uit, bijvoorbeeld `import sec_headers`
- **Snippets**: snippets per host aan/uit, bijvoorbeeld `import compression`
- **Plugins**: per-host plugins zoals CrowdSec en rate limit (alleen zichtbaar als ze globaal aan staan)
- **Advanced**: vrije Caddyfile-config die in het site-blok komt

### Redirect host (modal met tabs)

- **Redirect**
  - Source: één of meer (sub)domeinen
  - Scheme: `auto`, `https` of `http`
  - Destination: domein of volledige URL, met forward scheme `auto` / `https` / `http`
  - Access: HTTP-statuscode, 301/302/303/307/308 (redirect) of 403/404/410/503 (alleen een statuscode)
  - Pad en query behouden (`{uri}`)
  - Status: Enabled / Disabled
- **Headers** en **Snippets**, zoals bij proxy hosts

### Headers en Snippets

Verzamelingen headers of Caddyfile-fragmenten onder één naam, te bewerken in een code-editor. Per host zet je ze aan of uit. Met **Op alle hosts toepassen** wordt een set automatisch in elke host geïmporteerd. Je kunt ook een complete definitie plakken, zoals `(sec_headers) { ... }`; Caddy Proxy Manager haalt de naam en de inhoud er dan zelf uit.

Onder de eigen sets staan **standaard sjablonen** die je met één klik activeert: `cloudflare_headers`, `sec_headers` en `sec_headers_nocache` bij Headers, `block_ai_bots` en `compression` bij Snippets. Elk sjabloon heeft een omschrijving van wat het doet. Na het activeren is het een gewone set die je kunt bewerken, per host aanzetten of verwijderen. Bestaat de naam al, dan staat het sjabloon op "al actief".

De namen van header sets en snippets moeten samen uniek zijn, omdat ze in dezelfde Caddyfile terechtkomen. Namen die met `cpm_` beginnen zijn gereserveerd voor Caddy Proxy Manager zelf.

### Error pagina's (404 en 503)

Onder **Options > Error Pages** bewerk je de HTML van de 404- en de 503-pagina. Laat je ze ongemoeid, dan gebruikt Caddy Proxy Manager een ingebouwde standaardpagina. Die standaardpagina's zijn er in alle talen van de UI; kies de taal bij **Taal van de standaardpagina's**. Nieuwe installaties nemen de taal van de eerste beheerder over. Bestaande installaties houden Nederlands, tenzij de eerste gebruiker een andere taal had gekozen. Eigen HTML wordt niet vertaald. De HTML wordt als heredoc direct in de gegenereerde Caddyfile gezet, dus Caddy heeft geen externe URL of gedeeld volume nodig. Hiervoor is **Caddy 2.7 of nieuwer** nodig.

```
(cpm_disabled) {
	header Retry-After "3600"
	header Content-Type "text/html; charset=utf-8"
	header Cache-Control "no-store"
	respond <<CPM_HTML
		<!doctype html>...
		CPM_HTML 503
}

disabled.example.com {
	import cpm_disabled
}
```

- Uitgeschakelde proxy hosts en redirects blijven in Caddy staan en tonen de 503-pagina. Caddy blijft voor die domeinen dus ook certificaten vernieuwen. Wordt een domein ook door een ingeschakelde host gebruikt, dan wint die host en wordt het uitgeschakelde blok weggelaten.
- De 404-pagina is beschikbaar als `import cpm_error_404`, bijvoorbeeld in de Advanced-config van een host.
- Caddy-placeholders zoals `{host}` en `{uri}` worden ingevuld. Gebruik alleen inline CSS en afbeeldingen. De tekst `CPM_HTML` mag niet in de pagina staan.
- Met **Voorbeeld** bekijk je de opgeslagen versie in de browser (scripts worden daar niet uitgevoerd).

#### Onbekende hosts

Op dezelfde pagina kies je wat Caddy toont als er een domein binnenkomt waarvoor geen host bestaat:

| Keuze | Gegenereerd |
|---|---|
| Caddy-standaard | niets (geen catch-all) |
| 404-pagina | `import cpm_error_404` |
| Geen response (444) | `abort` |
| Redirect | `redir <url> 302` |
| Custom HTML | eigen HTML met status 404 |

De keuze komt in de snippet `(cpm_default_site)`, die in een catch-all blok `http:// { ... }` wordt geïmporteerd. Bekende hosts houden gewoon hun eigen site-blok en hun redirect naar HTTPS.

Via HTTPS heeft Caddy voor een onbekend domein geen certificaat, dus faalt de TLS-handshake. Met **Ook HTTPS afvangen** komt er ook een `https:// { tls internal { on_demand } ... }`-blok bij. Caddy maakt dan per onbekend domein een certificaat met zijn eigen CA. Browsers tonen daarbij een certificaatwaarschuwing, en Caddy maakt een certificaat aan voor elk domein dat naar je IP wijst.

### Caddyfile importeren

Op de Global-pagina kun je een bestaande Caddyfile plakken. Caddy Proxy Manager herkent:

- `(naam) { ... }` — header set als de body met `header` begint, anders snippet
- siteblokken met `reverse_proxy` — proxy hosts (path-gebonden `redir`/`respond` → extra config)
- siteblokken met site-wide `redir` / `respond` — redirect hosts
- `import naam` — koppeling naar header set of snippet
- global `{ }` — `admin`, `email`, en overige regels als extra global options

Gereserveerde `cpm_`-snippets en blokken van uitgeschakelde hosts (alleen `import cpm_disabled`) worden overgeslagen, zodat je een door Caddy Proxy Manager gegenereerde Caddyfile opnieuw kunt importeren.

Kies bij import **Samenvoegen** (bijwerken/toevoegen) of **Vervangen** (bestaande hosts, headers en snippets wissen). Path-gebonden `redir` / `respond` (bijv. favicon-redirects) horen bij een proxy host als extra config. Alleen een site-wide `redir`/`respond` naast `reverse_proxy` is ambigu en geeft een fout; er wordt dan niets opgeslagen. Plugins worden in v1 niet geïmporteerd.

### Opslag van de configuratie

Op de Global-pagina kies je hoe de configuratie bij Caddy komt:

| Opslag | Wat er gebeurt | Na een herstart van Caddy |
|---|---|---|
| **Geheugen** (standaard) | Alleen laden via de Admin API | Config is weg, tenzij Caddy met `--resume` draait of Caddy Proxy Manager opnieuw opstart |
| **Bestand + laden** | Caddyfile en importbestanden op schijf schrijven, daarna laden | Caddy leest dezelfde config gewoon uit de Caddyfile |

Bij **Bestand + laden** beheert Caddy Proxy Manager de hele Caddyfile in de gekozen map:

```
<map>/Caddyfile                                    global options + imports
<map>/cpm/cpm.caddy                                cpm_error_404, cpm_disabled, cpm_default_site
<map>/cpm/headers/<naam>.caddy                     één bestand per header set
<map>/cpm/snippets/<naam>.caddy                    één bestand per snippet
<map>/cpm/sites/proxy-0001-app.example.com.caddy   één bestand per proxy host
<map>/cpm/sites/redirect-0001-old.example.com.caddy
<map>/cpm/sites/zz-default.caddy                   catch-all voor onbekende hosts
```

```
# Beheerd door Caddy Proxy Manager - wijzigingen worden overschreven
{
	admin 0.0.0.0:2019
}

import /etc/caddy/cpm/cpm.caddy
import /etc/caddy/cpm/headers/*.caddy
import /etc/caddy/cpm/snippets/*.caddy
import /etc/caddy/cpm/sites/*.caddy
```

- Wijzig deze bestanden niet met de hand: bij de volgende wijziging schrijft Caddy Proxy Manager ze opnieuw. Eigen config hoort in snippets, header sets of de Advanced-tab van een host.
- Een bestaande Caddyfile die niet door Caddy Proxy Manager is geschreven, wordt eerst bewaard als `Caddyfile.cpm-backup-<datum>-<tijd>`.
- De map `cpm/` wordt in zijn geheel vervangen (eerst opgebouwd als `cpm.new/`, dan omgewisseld). Bestanden van verwijderde hosts verdwijnen dus vanzelf.
- Alleen config die Caddy via `/adapt` heeft geaccepteerd, komt op schijf.
- `cpm/cpm.caddy` wordt zonder `*` geïmporteerd. Klopt het pad niet, dan weigert Caddy de config met *File to import not found*, in plaats van stil een config zonder sites te laden.
- De config-geschiedenis bewaart ook de bestanden; een rollback zet ze terug.
- De knop **Test** controleert of Caddy Proxy Manager in de map kan schrijven en of Caddy de bestanden leest. Overschakelen naar Bestand + laden gebeurt alleen als die test slaagt.
- Schakel je terug naar Geheugen, dan blijven de bestanden staan. Start Caddy daarna niet meer met die Caddyfile.

Op de Global-pagina vul je twee paden in, omdat Caddy Proxy Manager en Caddy dezelfde map soms onder een ander pad zien:

- **Map voor Caddy Proxy Manager**: waar Caddy Proxy Manager schrijft. Draait Caddy Proxy Manager in Docker, dan is dit een pad *binnen de container*. Zonder volume-mount komen de bestanden dus alleen in de container terecht en ziet Caddy ze nooit.
- **Dezelfde map zoals Caddy hem ziet**: het pad in de `import`-regels. Leeg laten als het pad voor beide gelijk is. Dat is het eenvoudigst: mount de map in elke container op `/etc/caddy`.

#### Installatie per situatie

| Situatie | Map voor Caddy Proxy Manager | Map zoals Caddy hem ziet | Caddy Admin URL |
|---|---|---|---|
| Caddy direct op de server, Caddy Proxy Manager in Docker | `/etc/caddy` | leeg | `http://<IP van de server>:2019` |
| Caddy en Caddy Proxy Manager allebei in Docker | `/etc/caddy` | leeg | `http://caddy:2019` |
| Caddy en Caddy Proxy Manager allebei direct op de server | `/etc/caddy` | leeg | `http://localhost:2019` |
| Caddy op een andere machine | - | - | gebruik **Geheugen** |
| Alles in één container | `/etc/caddy` (al ingesteld) | leeg | `http://localhost:2019` (al ingesteld) |

De `CPM_CONFIG_*`-variabelen zijn alleen startwaarden. Vul je de paden op de Global-pagina in, dan zijn ze niet nodig. Een volume-mount is wel altijd nodig als Caddy Proxy Manager in Docker draait.

Na het instellen: start Caddy Proxy Manager opnieuw (`docker compose up -d`), klik op de Global-pagina bij **Opslag van de configuratie** op **Test**, en daarna op **Opslaan en toepassen**.

##### Caddy direct op de server, Caddy Proxy Manager in Docker

Gebruik [docker-compose.app.yml](docker-compose.app.yml) en image `cpm-app`:

```bash
docker compose -f docker-compose.app.yml up -d
```

```yaml
services:
  cpm:
    build:
      context: .
      dockerfile: Dockerfile.app
    image: cpm-app:latest
    container_name: cpm
    restart: unless-stopped
    ports:
      - "8080:8080"
      - "9514:9514"
    environment:
      CPM_CADDY_ADMIN_URL: "http://192.168.1.10:2019"   # IP van de server zelf
      CPM_LOG_LISTEN: ":9514"
    volumes:
      - scpm_data:/data
      - /etc/caddy:/etc/caddy

volumes:
  scpm_data:
```

Of pull vanaf GHCR: `ghcr.io/r0gger/cpm-app:latest`.

Geef eenmalig rechten op de server:

```bash
sudo chgrp -R caddy /etc/caddy
sudo chmod 2775 /etc/caddy               # setgid: nieuwe bestanden krijgen groep caddy
sudo setfacl -m u:65532:rwx /etc/caddy   # Caddy Proxy Manager draait in de container als uid 65532
```

- Caddy Proxy Manager schrijft bestanden met rechten `0640` en mappen met `0750`. De gebruiker `caddy` leest ze via de groep.
- Gebruik als Admin URL het IP van de server, niet `localhost`: vanuit de container wijst `localhost` naar de container zelf. **Admin listen** moet dan `0.0.0.0:2019` zijn (of het IP van de server). Publiceer poort 2019 nooit op internet.
- De standaard systemd-service van Caddy start met `--config /etc/caddy/Caddyfile`. `systemctl reload caddy` en een herstart laden dus gewoon de config van Caddy Proxy Manager.
- `setfacl` zit in het pakket `acl` (`sudo apt install acl`).

##### Caddy en Caddy Proxy Manager allebei in Docker

Deel een **map** tussen beide containers en mount die in allebei op `/etc/caddy`. Mount geen los bestand: een bind-mount op één bestand breekt zodra Caddy Proxy Manager het bestand vervangt.

```yaml
services:
  cpm:
    build:
      context: .
      dockerfile: Dockerfile.app
    image: cpm-app:latest
    container_name: cpm
    restart: unless-stopped
    ports:
      - "8080:8080"
      - "9514:9514"
    environment:
      CPM_CADDY_ADMIN_URL: "http://caddy:2019"
      CPM_LOG_LISTEN: ":9514"
    volumes:
      - scpm_data:/data
      - ./caddy:/etc/caddy

  caddy:
    image: caddy:2
    container_name: caddy
    restart: unless-stopped
    command: caddy run --config /etc/caddy/Caddyfile
    ports:
      - "80:80"
      - "443:443"
      - "443:443/udp"
    volumes:
      - ./caddy:/etc/caddy:ro
      - caddy_data:/data
      - caddy_config:/config

volumes:
  scpm_data:
  caddy_data:
  caddy_config:
```

Eenmalig, in de map van de compose-file:

```bash
mkdir caddy
sudo chown 65532:65532 caddy
printf '{\n\tadmin 0.0.0.0:2019\n}\n' > caddy/Caddyfile
```

- Start Caddy **zonder** `--resume`. Met `--resume` laadt Caddy bij een herstart zijn eigen `autosave.json` in plaats van de Caddyfile van Caddy Proxy Manager.
- De minimale Caddyfile opent de Admin API, zodat Caddy Proxy Manager Caddy bij de eerste start kan bereiken. Bij de eerste keer opslaan wordt hij als back-up bewaard en vervangen.
- Zet bij **Logs naar Caddy Proxy Manager** het adres `cpm:9514`.

##### Caddy en Caddy Proxy Manager allebei direct op de server

Caddy Proxy Manager draait dan als eigen gebruiker, bijvoorbeeld `cpm`:

```bash
sudo chgrp -R caddy /etc/caddy
sudo chmod 2775 /etc/caddy
sudo usermod -aG caddy cpm
```

Zet **Admin listen** en de Caddy Admin URL op `localhost:2019`. Zo is de Admin API niet vanaf het netwerk bereikbaar.

##### Alles in één container

Dit is de standaard installatie met [Dockerfile](Dockerfile) en [docker-compose.yml](docker-compose.yml) (image `cpm` / `ghcr.io/r0gger/cpm:latest`). Caddy Proxy Manager en Caddy draaien samen in één container, op basis van het officiële image `caddy:2-alpine`. Caddy Proxy Manager is het hoofdproces en start Caddy zelf (`CPM_CADDY_RUN`). Alles staat al goed ingesteld:

- Caddy Admin URL `http://localhost:2019` en Admin listen `localhost:2019`
- opslag **Bestand + laden** in `/etc/caddy`
- logs via `127.0.0.1:9514`

Poort 2019 en 9514 zijn dus alleen binnen de container bereikbaar.

```bash
docker compose up -d
```

De container publiceert `80`, `443`, `443/udp` en `8080`.

- Stopt Caddy onverwacht, dan stopt ook Caddy Proxy Manager, met exit code 1. Docker start de container dan opnieuw (`restart: unless-stopped`). `docker stop` stopt eerst de webinterface en daarna Caddy.
- De logs van Caddy en Caddy Proxy Manager staan samen in `docker logs cpm`.
- Het gepubliceerde image bevat geen plugins. Zet de modules die je nodig hebt (gescheiden door spaties) in `CADDY_PLUGINS` onder `args` in het compose-bestand; Caddy wordt dan bij het bouwen met xcaddy gebouwd. Neem de modules over van het xcaddy-commando onderaan de Plugins-pagina en bouw opnieuw met `docker compose up -d --build`. Zonder compose: `docker build --build-arg CADDY_PLUGINS="github.com/WeidiDeng/caddy-cloudflare-ip" -t cpm .`
- Heb je al een eigen Caddy-image met plugins, gebruik dat dan als basis met `--build-arg CADDY_IMAGE=mijn-caddy:latest` (of `CADDY_IMAGE` onder `args`) en laat `CADDY_PLUGINS` leeg. Het image moet een Linux-image zijn met `caddy` in het `PATH`. Caddy Proxy Manager is een statische binary en heeft verder niets nodig.
- De container draait als root, net als het officiële Caddy-image.

Opslag: je kunt **named volumes** of **bind mounts** gebruiken, en ze ook mengen. Een bind mount voor `/etc/caddy` maakt het bijvoorbeeld makkelijk om de Caddyfile op de host te bekijken.

| Pad in de container | Inhoud | Back-up |
|---|---|---|
| `/data` | `cpm/` (database, `secret.key`, logs) en `caddy/` (certificaten en ACME-accounts) | Ja |
| `/etc/caddy` | `Caddyfile` en de importbestanden in `cpm/` | Niet nodig: Caddy Proxy Manager schrijft ze opnieuw bij **Re-apply** |
| `/config` | `autosave.json` van Caddy | Niet nodig |

```yaml
    volumes:
      # Named volumes (standaard)
      - cpm_data:/data
      - caddy_config:/config
      - caddy_etc:/etc/caddy
      # Of bind mounts (mappen naast het compose-bestand):
      # - ./data:/data
      # - ./config:/config
      # - ./caddy:/etc/caddy
```

Bij bind mounts:

- Mount altijd een **map**, nooit een los bestand. Caddy Proxy Manager vervangt bestanden door ze opnieuw te schrijven en daarna te hernoemen. Een bind mount op één bestand breekt daardoor.
- De mappen hoeven niet te bestaan of gevuld te zijn. Docker maakt ze aan. Ontbreekt de Caddyfile, dan schrijft Caddy Proxy Manager eerst een minimale versie (`{ admin localhost:2019 }`) en start daarna pas Caddy. Een bestaande Caddyfile blijft staan en wordt bij de eerste keer opslaan als `Caddyfile.cpm-backup-<datum>-<tijd>` bewaard.
- De bestanden op de host zijn van root. Gebruik `sudo` om ze te lezen.
- Met SELinux (Fedora, RHEL) zet je `:Z` achter de mount, bijvoorbeeld `./caddy:/etc/caddy:Z`.

Bij de eerste start met een named volume gebruikt Caddy de standaard-Caddyfile uit het image. Die wordt ook bewaard als back-up zodra je voor het eerst iets opslaat.

##### Caddy op een andere machine

Caddy Proxy Manager kan dan niet in de map van Caddy schrijven. Gebruik **Geheugen** en start Caddy met `--resume`. Haal in dat geval de regel `- /etc/caddy:/etc/caddy` uit [docker-compose.app.yml](docker-compose.app.yml). Een gedeelde netwerkmap (bijvoorbeeld NFS) die op beide machines is gemount, werkt ook; vul dan op de Global-pagina beide paden in.

### Plugins

Caddy-plugins moeten in je Caddy-build zitten. Caddy Proxy Manager genereert alleen de configuratie. Ondersteund:

| Plugin | Module | Werking |
|---|---|---|
| Cloudflare DNS | `github.com/caddy-dns/cloudflare` | `acme_dns cloudflare <token>` (token van de Global-pagina) |
| TransIP DNS | `github.com/caddy-dns/transip` | `acme_dns transip <login> <pad naar private key>` |
| Hetzner DNS | `github.com/caddy-dns/hetzner/v2` | `acme_dns hetzner <token>` |
| DuckDNS | `github.com/caddy-dns/duckdns` | `acme_dns duckdns <token>` |
| Dynamic DNS | `github.com/mholt/caddy-dynamicdns` | Globaal `dynamic_dns { ... }` met een van de DNS-providers hierboven |
| Cloudflare trusted proxies | `github.com/WeidiDeng/caddy-cloudflare-ip` | Globaal `servers { trusted_proxies cloudflare }` |
| CrowdSec bouncer | `github.com/hslatman/caddy-crowdsec-bouncer/http` | Globaal `crowdsec { ... }`, per host `crowdsec` |
| Rate limit | `github.com/mholt/caddy-ratelimit` | Per host een `rate_limit`-zone per client-IP |
| GeoIP (MaxMind) | `github.com/porech/caddy-maxmind-geolocation` | Per host 403 voor landen buiten/binnen de lijst |
| Cache | `github.com/caddyserver/cache-handler` + `github.com/darkweak/storages/otter/caddy` | Globaal `cache { ... }`, per host `cache` |
| Caddy Defender | `pkg.jsn.cam/caddy-defender` | Per host `defender <actie> { ranges ... }` |

Er kan maar één DNS-plugin (Cloudflare, TransIP, Hetzner of DuckDNS) tegelijk aan staan. Het volledige xcaddy-commando voor alle plugins staat onderaan de Plugins-pagina.

Staat een plugin aan die niet in je build zit, dan weigert Caddy de config en geeft Caddy Proxy Manager een melding met het bijbehorende xcaddy-commando.

### Logs

De Caddy Admin API kan geen logs teruggeven. Daarom stuurt Caddy zijn logs als JSON over TCP (`output net`) naar een log-collector in Caddy Proxy Manager, standaard op poort `9514` (`CPM_LOG_LISTEN`). Hiervoor is **Caddy 2.7 of nieuwer** nodig.

Instellen:

1. Publiceer poort 9514 van de Caddy Proxy Manager-container (staat al in [docker-compose.app.yml](docker-compose.app.yml); bij all-in-one luistert de collector alleen binnen de container).
2. Vul op de Global-pagina bij **Logs naar Caddy Proxy Manager** het adres in waarop Caddy de collector bereikt, bijvoorbeeld `192.168.1.20:9514`, of `cpm:9514` als beide containers in hetzelfde Docker-netwerk zitten. Bij all-in-one is `127.0.0.1:9514` al ingesteld. Kies ook het minimale niveau voor de systeemlogs (standaard INFO).
3. Sla op. Caddy Proxy Manager zet dan deze regels in de Caddyfile:

```
{
	log cpm_system {
		output net 192.168.1.20:9514 {
			soft_start
		}
		format json
		level INFO
		exclude http.log.access
	}
}

app.example.com {
	log cpm_proxy_5 {
		output net 192.168.1.20:9514 {
			soft_start
		}
		format json
	}
	reverse_proxy 192.168.1.213:3003
}
```

Door `soft_start` blijft Caddy gewoon draaien als Caddy Proxy Manager even niet bereikbaar is. De standaard-logs van Caddy (`docker logs caddy`) blijven ook gewoon werken.

Op de **Logs**-pagina kies je:

- **Bron**: *System* (certificaten, config-reloads, fouten) of één proxy- of redirect-host (de access logs van die host: status, methode, pad, duur, client-IP en user-agent)
- **Niveau**: All Levels, DEBUG, INFO, WARN, ERROR, PANIC of FATAL (exacte match). In access logs staan 5xx-responses als ERROR.
- **Zoeken** in de regels, en het aantal regels (100 tot 1000)
- **Live** / **Paused**: nieuwe regels verschijnen direct, of de weergave staat stil
- **Refresh** laadt de regels opnieuw. **Download** geeft het volledige bewaarde log van de bron als tekstbestand, met het gekozen niveau en de zoekterm toegepast.

Caddy Proxy Manager bewaart per bron de laatste 5000 regels in het geheugen en alles in `logs/<bron>.log` in de datamap. Elk bestand roteert bij 10 MB, en er wordt één oud bestand (`.1`) bewaard.

> **Let op:** de collector heeft geen authenticatie. Publiceer poort 9514 nooit op internet. Met `CPM_LOG_ALLOW` (bijvoorbeeld `192.168.1.10` of `172.16.0.0/12`) accepteer je alleen logs van je Caddy-host.

## Ontwikkeling

```bash
go test ./...                              # alle tests
go test ./internal/caddy -run . -update   # golden files van de generator bijwerken
```

Projectstructuur:

```
cmd/cpm/           main
internal/config/   environment variables
internal/db/       SQLite + migraties
internal/models/   datamodel en repositories
internal/caddy/    Caddyfile-generator, bestanden op schijf, Admin API-client, apply/rollback, plugins
internal/logs/     log-collector (TCP), opslag per bron, live-stream
internal/auth/     sessies, wachtwoorden, CSRF
internal/web/      HTTP-handlers en rendering
web/templates/     Tabler-templates
web/static/        Tabler, CodeMirror, iconen, app.js
```
