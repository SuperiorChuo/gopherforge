# Build backend with Go 1.27.
# fast-deploy 快路径：--build-arg MAIN_SRC=prebuilt 时产物直接取本机交叉编译的 .bin/main，
# BuildKit 只构建被引用的阶段，容器内编译（builder）整段跳过；缺省仍在容器内编译。
ARG MAIN_SRC=builder
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG GOPROXY=https://proxy.golang.org,direct
ARG GOSUMDB=sum.golang.org
WORKDIR /app

# Single-module: go.mod at services/ root (module convergence 2026-08).
COPY go.mod go.sum ./

RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY shared/pkg ./shared/pkg
COPY api/gen ./api/gen
COPY monitor/cmd ./monitor/cmd
COPY monitor/docs ./monitor/docs
COPY monitor/internal ./monitor/internal

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o main ./monitor/cmd/main.go

# Run the backend on a pinned Alpine image as an unprivileged user.
FROM scratch AS prebuilt
COPY monitor/.bin/main /app/main

FROM ${MAIN_SRC} AS main-src

FROM alpine:3.24

WORKDIR /app

# tzdata is required: the libpq DSN pins TimeZone=Asia/Shanghai and pgx
# resolves it via the local zoneinfo database.
RUN apk upgrade --no-cache && apk add --no-cache tzdata \
    && addgroup -S app && adduser -S app -G app && mkdir -p ./logs && chown -R app:app /app

COPY --from=main-src --chown=app:app /app/main .
# 上下文换到 services/ 后，这两份资源要带 monitor/ 前缀（迁移已独立到 migrator）
COPY --chown=app:app monitor/configs ./configs
COPY --chown=app:app monitor/resources ./resources
# 仓库/rsync 常排除 configs/config.yaml；compose 靠环境变量覆盖密钥
RUN if [ ! -f ./configs/config.yaml ]; then cp ./configs/config.example.yaml ./configs/config.yaml; fi \
    && chown app:app ./configs/config.yaml

USER app

EXPOSE 8081

CMD ["./main"]
