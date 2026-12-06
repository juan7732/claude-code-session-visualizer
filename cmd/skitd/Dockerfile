# syntax=docker/dockerfile:1.7
# Multi-stage image for skitd (ADR 0013): the self-hosted SessionKit vault
# daemon and read-only web UI. Builds static Go for linux/arm64 (Raspberry Pi 5)
# or linux/amd64 and runs rootless as UID/GID 1000:1000 against /data.

FROM --platform=$BUILDPLATFORM golang:1.26.11-bookworm AS build
ARG TARGETOS=linux
ARG TARGETARCH=arm64
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY sessionkit/ ./sessionkit/
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-X main.version=${VERSION}" -o /out/skitd ./cmd/skitd

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /out/skitd /usr/local/bin/skitd
USER 1000:1000
VOLUME ["/data"]
EXPOSE 8480
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8480/healthz >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/skitd"]
CMD ["--listen", "0.0.0.0:8480", "--home", "/data"]
