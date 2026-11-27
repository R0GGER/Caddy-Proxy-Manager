# App-only image (CPM without Caddy): ghcr.io/r0gger/cpm-app:latest
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/cpm ./cmd/cpm \
    && mkdir -p /out/data

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/cpm /cpm
COPY --from=build --chown=nonroot:nonroot /out/data /data
ENV CPM_DATA_DIR=/data \
    CPM_PORT=8080 \
    CPM_LOG_LISTEN=:9514
VOLUME ["/data"]
EXPOSE 8080 9514
USER nonroot:nonroot
ENTRYPOINT ["/cpm"]
