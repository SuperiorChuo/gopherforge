# Build standalone goose migrator binary with Go 1.27.
# fast-deploy 快路径：--build-arg MAIN_SRC=prebuilt 时产物直接取本机交叉编译的 .bin/migrate。
ARG MAIN_SRC=builder
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder

ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /app
ENV GOPROXY=https://goproxy.cn,direct
ENV GOSUMDB=sum.golang.google.cn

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
RUN apk add --no-cache tzdata \
    && addgroup -S app && adduser -S app -G app && chown -R app:app /app

COPY --from=main-src --chown=app:app /app/migrate .
COPY --chown=app:app migrator/configs ./configs
# 迁移真源仍统一存放在 monitor/migrations（所有发布门禁与 codegen 共用同一真源）。
COPY --chown=app:app monitor/migrations ./migrations
RUN if [ ! -f ./configs/config.yaml ]; then cp ./configs/config.example.yaml ./configs/config.yaml; fi \
    && chown app:app ./configs/config.yaml

USER app

CMD ["./migrate", "-config", "./configs/config.yaml", "-dir", "./migrations", "up"]
