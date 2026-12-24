# Build standalone goose migrator binary with Go 1.27.
# Fast-deploy path: --build-arg MAIN_SRC=prebuilt uses the locally cross-compiled .bin/migrate binary.
ARG MAIN_SRC=builder
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG GOPROXY=https://proxy.golang.org,direct
ARG GOSUMDB=sum.golang.org
WORKDIR /app

# Single-module: go.mod at services/ root.
COPY go.mod go.sum ./

RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY shared/pkg ./shared/pkg
COPY migrator/cmd ./migrator/cmd
COPY migrator/internal ./migrator/internal

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o migrate ./migrator/cmd/migrate

FROM scratch AS prebuilt
COPY migrator/.bin/migrate /app/migrate

FROM ${MAIN_SRC} AS main-src

FROM alpine:3.24

WORKDIR /app

# tzdata is required: the libpq DSN pins TimeZone=Asia/Shanghai and pgx
# resolves it via the local zoneinfo database.
RUN apk upgrade --no-cache && apk add --no-cache tzdata \
    && addgroup -S app && adduser -S app -G app && chown -R app:app /app

COPY --from=main-src --chown=app:app /app/migrate .
COPY --chown=app:app migrator/configs ./configs
# Migrations stay unified under monitor/migrations as the single source of truth for release gates and codegen.
COPY --chown=app:app monitor/migrations ./migrations
RUN if [ ! -f ./configs/config.yaml ]; then cp ./configs/config.example.yaml ./configs/config.yaml; fi \
    && chown app:app ./configs/config.yaml

USER app

CMD ["./migrate", "-config", "./configs/config.yaml", "-dir", "./migrations", "up"]
