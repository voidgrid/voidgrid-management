# syntax=docker/dockerfile:1

# One process (the app, PID 1) and its data on /data.

# Test toolchain shared by the image build and scripts/test.sh. gcc and
# musl-dev are only for `-race` (cgo).
FROM golang:1.27-alpine AS testenv
RUN apk add --no-cache gcc musl-dev

# Tests gate the image: a failing vet or test fails the build.
FROM testenv AS builder
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN go vet ./...
RUN go test -race ./...
RUN CGO_ENABLED=0 go build -ldflags="-s -w -X github.com/voidgrid/voidgrid-management/internal/version.Version=${VERSION}" \
    -o /out/voidgrid-management ./cmd/voidgrid-management

# The Docker CLI and the Compose plugin come from the official image, pinned by tag, so their versions only
# change when this line does. Stack runs `docker compose`.
FROM docker:29-cli AS dockercli

FROM alpine:3.22
# git: stack keeps its history in git.
RUN apk add --no-cache ca-certificates git
COPY --from=dockercli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=dockercli /usr/local/libexec/docker/cli-plugins/docker-compose /usr/local/libexec/docker/cli-plugins/docker-compose
COPY --from=builder /out/voidgrid-management /usr/local/bin/voidgrid-management
RUN addgroup -g 1000 voidgrid && \
    adduser -D -H -u 1000 -G voidgrid voidgrid && \
    mkdir -p /data && chown 1000:1000 /data
USER 1000:1000
ENV VGM_LISTEN_ADDR=0.0.0.0:8800
VOLUME ["/data"]
EXPOSE 8800
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8800/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/voidgrid-management"]
