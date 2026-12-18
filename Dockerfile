FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/homehub/ ./cmd/homehub/
RUN go test ./... && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /homehub ./cmd/homehub
FROM alpine:3.22
ARG VERSION=dev
LABEL org.opencontainers.image.source="https://github.com/popowk/HomeHub" org.opencontainers.image.title="HomeHub" org.opencontainers.image.version="$VERSION"
RUN apk add --no-cache ca-certificates curl jq su-exec && addgroup -S -g 10001 hub && adduser -S -D -H -u 10001 -G hub hub && mkdir -p /data && chown 10001:10001 /data
COPY --from=build /homehub /usr/local/bin/homehub
COPY --chmod=755 updater.sh /usr/local/bin/homehub-supervisor
COPY --chmod=755 container-entrypoint.sh /usr/local/bin/homehub-entrypoint
USER 10001:10001
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s CMD curl --proxy "" --noproxy "*" -fsS http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/homehub-entrypoint"]
