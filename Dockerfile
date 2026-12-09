# syntax=docker/dockerfile:1

# Web UI: static files, built once on the build machine's architecture.
FROM --platform=$BUILDPLATFORM node:lts-alpine AS web
WORKDIR /web
RUN npm install -g pnpm@12
COPY web/package.json web/pnpm-lock.yaml ./
RUN --mount=type=cache,target=/root/.local/share/pnpm/store pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

# Server: a static Go binary with the UI embedded.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
ARG TARGETOS TARGETARCH
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/phinema ./cmd/phinema

FROM alpine:3
# ffmpeg converts video on the graphics chip through VA-API when the
# container is given /dev/dri (see docker-compose.yml). The drivers: Mesa's
# for AMD, and for Intel, which exist for x86-64 only, the current one, the
# one for chips before Broadwell, and the Quick Sync runtime.
RUN apk add --no-cache ca-certificates ffmpeg mesa-va-gallium \
    && if [ "$(apk --print-arch)" = "x86_64" ]; then \
         apk add --no-cache intel-media-driver libva-intel-driver onevpl-intel-gpu; \
       fi \
    && adduser -D -u 1000 phinema \
    && mkdir /data && chown phinema /data
COPY --from=build /out/phinema /usr/local/bin/phinema
USER phinema
ENV PHINEMA_DATA=/data
VOLUME /data
# 8080: web UI and API. 42069: BitTorrent peer port.
EXPOSE 8080 42069/tcp 42069/udp
ENTRYPOINT ["phinema"]
