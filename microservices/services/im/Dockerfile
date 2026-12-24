# fast-deploy 快路径：--build-arg MAIN_SRC=prebuilt 时产物直接取本机交叉编译的 .bin/main，
# BuildKit 只构建被引用的阶段，容器内编译（builder）整段跳过；缺省仍在容器内编译。
ARG MAIN_SRC=builder
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG GOPROXY=https://proxy.golang.org,direct
ARG GOSUMDB=sum.golang.org
WORKDIR /app
# 依赖下载层只拷两侧 go.mod/go.sum，改源码不打穿模块缓存；模块与编译缓存挂 BuildKit cache mount 做增量。
# Single-module: go.mod at services/ root (module convergence 2026-08).
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY shared/pkg ./shared/pkg
COPY api/gen ./api/gen
COPY im/cmd ./im/cmd
COPY im/internal ./im/internal
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o main ./im/cmd/main.go

FROM scratch AS prebuilt
COPY im/.bin/main /app/main

FROM ${MAIN_SRC} AS main-src

FROM alpine:3.24
WORKDIR /app
RUN apk upgrade --no-cache && apk add --no-cache tzdata wget \
    && addgroup -S app && adduser -S app -G app \
    && mkdir -p ./logs ./uploads && chown -R app:app /app
COPY --from=main-src --chown=app:app /app/main .
COPY --chown=app:app ./im/web-visitor ./web-visitor
COPY --chown=app:app ./im/web-widget ./web-widget
USER app
EXPOSE 8088
CMD ["./main"]
