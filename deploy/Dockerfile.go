# syntax=docker/dockerfile:1
# SPDX-FileCopyrightText: 2026 Axolotl Team
# SPDX-License-Identifier: AGPL-3.0-or-later

# Build any Go service: docker build -f deploy/Dockerfile.go --build-arg APP=gateway -t axl-gateway .
ARG GO_VERSION=1.27
FROM golang:${GO_VERSION} AS build
ARG APP
WORKDIR /src
COPY packages/go/servicekit ./packages/go/servicekit
COPY packages/go/contracts ./packages/go/contracts
COPY apps/${APP} ./apps/${APP}
WORKDIR /src/apps/${APP}
ENV GOWORK=off CGO_ENABLED=0
# Module mirrors for networks where proxy.golang.org is slow or blocked.
ARG GOPROXY=https://goproxy.cn|https://goproxy.io|https://proxy.golang.org|direct
ARG GOSUMDB=sum.golang.google.cn
ENV GOPROXY=${GOPROXY} GOSUMDB=${GOSUMDB}
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/app ./cmd/${APP} \
    && mkdir -p /out/data/dist

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/app /app
# Pre-create writable volume mount points owned by the nonroot user (uid 65532).
COPY --from=build --chown=65532:65532 /out/data /data
USER nonroot:nonroot
ENTRYPOINT ["/app"]
