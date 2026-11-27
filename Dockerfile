# All-in-one image (CPM + Caddy): ghcr.io/r0gger/cpm:latest
ARG CADDY_IMAGE=caddy:2-alpine
ARG CADDY_BUILDER_IMAGE=caddy:2-builder-alpine

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/cpm ./cmd/cpm

# Builds Caddy with xcaddy only when CADDY_PLUGINS (space-separated modules) is set;
# otherwise /out stays empty and the caddy binary of CADDY_IMAGE is used.
FROM ${CADDY_BUILDER_IMAGE} AS caddy
ARG CADDY_PLUGINS=""
RUN mkdir -p /out && if [ -n "$CADDY_PLUGINS" ]; then \
      set --; for p in $CADDY_PLUGINS; do set -- "$@" --with "$p"; done; \
      xcaddy build "$@" --output /out/caddy; \
    fi

FROM ${CADDY_IMAGE}
COPY --from=caddy /out/ /usr/local/bin/
COPY --from=build /out/cpm /usr/bin/cpm
ENV CPM_DATA_DIR=/data/cpm \
    CPM_PORT=8080 \
    CPM_LOG_LISTEN=127.0.0.1:9514 \
    CPM_LOG_ADDRESS=127.0.0.1:9514 \
    CPM_CADDY_ADMIN_URL=http://localhost:2019 \
    CPM_ADMIN_LISTEN=localhost:2019 \
    CPM_CONFIG_MODE=file \
    CPM_CONFIG_DIR=/etc/caddy \
    CPM_CADDY_RUN="caddy run --config /etc/caddy/Caddyfile --adapter caddyfile"
VOLUME ["/data", "/config", "/etc/caddy"]
EXPOSE 80 443 443/udp 8080
ENTRYPOINT ["/usr/bin/cpm"]
