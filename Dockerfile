# All-in-one image (CPM + Caddy): ghcr.io/r0gger/cpm:latest
ARG CADDY_VERSION=2.11.9
ARG CADDY_IMAGE=caddy:${CADDY_VERSION}-alpine
ARG CADDY_BUILDER_IMAGE=caddy:${CADDY_VERSION}-builder-alpine

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/cpm ./cmd/cpm

# Builds Caddy with xcaddy only when CADDY_PLUGINS (space-separated modules) is set;
# with CADDY_PLUGINS="" /out stays empty and the caddy binary of CADDY_IMAGE is used.
FROM --platform=$BUILDPLATFORM ${CADDY_BUILDER_IMAGE} AS caddy
ARG TARGETOS TARGETARCH
ARG CADDY_PLUGINS="\
    github.com/muety/caddy-plausible-plugin \
    github.com/jonaharagon/caddy-umami \
    github.com/mholt/caddy-dynamicdns \
    github.com/caddy-dns/cloudflare \
    github.com/caddy-dns/duckdns \
    github.com/caddy-dns/digitalocean \
    github.com/caddy-dns/hetzner/v2 \
    github.com/caddy-dns/ovh \
    github.com/caddy-dns/godaddy \
    github.com/caddy-dns/googleclouddns \
    github.com/caddy-dns/namecheap \
    github.com/caddy-dns/route53 \
    github.com/caddy-dns/transip \
    github.com/corazawaf/coraza-caddy/v2 \
    github.com/Javex/caddy-fail2ban \
    github.com/porech/caddy-maxmind-geolocation \
    github.com/hslatman/caddy-crowdsec-bouncer/http \
    github.com/mholt/caddy-ratelimit \
    pkg.jsn.cam/caddy-defender \
    github.com/aaronfrancis635/caddy-spamhaus \
    github.com/WeidiDeng/caddy-cloudflare-ip \
    github.com/mholt/caddy-webdav \
    github.com/caddyserver/cache-handler \
    github.com/darkweak/storages/otter/caddy"
RUN mkdir -p /out && if [ -n "$CADDY_PLUGINS" ]; then \
      set --; for p in $CADDY_PLUGINS; do set -- "$@" --with "$p"; done; \
      CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH xcaddy build "$@" --output /out/caddy; \
    fi

FROM ${CADDY_IMAGE}
ARG CADDY_VERSION
LABEL io.cpm.caddy.version=${CADDY_VERSION}
COPY --from=caddy /out/ /usr/local/bin/
COPY --from=build /out/cpm /usr/bin/cpm
ENV CPM_DATA_DIR=/data/cpm \
    CPM_PORT=8080 \
    CPM_LOG_LISTEN=127.0.0.1:9514 \
    CPM_LOG_ADDRESS=127.0.0.1:9514 \
    CPM_ACCESS_ADDRESS=127.0.0.1:8080 \
    CPM_CADDY_ADMIN_URL=http://localhost:2019 \
    CPM_ADMIN_LISTEN=localhost:2019 \
    CPM_CONFIG_MODE=file \
    CPM_CONFIG_DIR=/etc/caddy \
    CPM_CADDY_RUN="caddy run --config /etc/caddy/Caddyfile --adapter caddyfile"
VOLUME ["/data", "/config", "/etc/caddy"]
EXPOSE 80 443 443/udp 8080
ENTRYPOINT ["/usr/bin/cpm"]
