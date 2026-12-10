SHELL := /bin/sh
MICRO_ROOT := $(dir $(abspath $(lastword $(MAKEFILE_LIST))))
ALL_GO_PKGS := ./shared/... ./auth/... ./identity/... ./system/... ./audit/... ./file/... ./monitor/... ./ai/... ./notify/... ./bpm/... ./im/... ./ticket/... ./cc/... ./cmd/...

.PHONY: help
help:
	@echo "GopherForge 微服务工程 (microservices/) 可用目标:"
	@echo "  compose-up         启动完整微服务栈"
	@echo "  compose-down       停止应用栈（保留 infra 数据服务）"
	@echo "  compose-monitoring 启动含监控 profile 的栈"
	@echo "  dev-allinone       本地启动双模核心单体 (allinone-core)"
	@echo "  dev-air            使用 Air 启动 allinone-core 热重载"
	@echo "  dev-backend        本地启动 services/monitor（独立模式）"
	@echo "  dev-auth           本地启动 auth-service（独立模式）"
	@echo "  dev-frontend       本地启动 React 前端"
	@echo "  new-service        生成合规新微服务骨架 (NAME=billing PORT=8099)"
	@echo "  openapi            聚合 12 服务生成 OpenAPI 3.1 + 前端 TS 类型"
	@echo "  test               全量 12 服务 Go 测试 + 前端测试/构建 + 契约测试"
	@echo "  lint               全量 go vet / golangci-lint + 前端 oxlint + i18n"
	@echo "  smoke-api          API 冒烟（需已启动网关）"
	@echo "  migrate-up         应用数据库迁移"
	@echo "  status             查看容器与本地端口状态"
	@echo "  logs               查看最近服务日志"

.PHONY: compose-infra
compose-infra:
	docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
		docker network create --subnet 172.28.0.0/16 go-admin-kit-net
	docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d

.PHONY: compose-up
compose-up: compose-infra
	docker compose --profile compose-fallback up -d --build

.PHONY: compose-down
compose-down:
	docker compose --profile compose-fallback --profile monitoring --profile tracing down

.PHONY: compose-monitoring
compose-monitoring: compose-infra
	docker compose --profile compose-fallback --profile monitoring up -d --build

.PHONY: dev-allinone
dev-allinone:
	cd services && CGO_ENABLED=0 go run ./cmd/allinone

.PHONY: dev-air
dev-air:
	cd services && air -c .air.toml

.PHONY: dev-backend
dev-backend:
	cd services && CGO_ENABLED=0 go run ./monitor/cmd/main.go

.PHONY: dev-auth
dev-auth:
	cd services && CGO_ENABLED=0 go run ./auth/cmd

.PHONY: build-server
build-server:
	cd services && CGO_ENABLED=0 go build -trimpath -o .bin/allinone ./cmd/allinone

.PHONY: dev-frontend
dev-frontend:
	cd web && npm run dev -- --host 127.0.0.1 --port 5174

.PHONY: new-service
new-service:
	@if [ -z "$(NAME)" ]; then echo "Usage: make new-service NAME=billing PORT=8099"; exit 1; fi
	cd services && go run ./cmd/scaffold new service $(NAME) --port $(or $(PORT),8099)

.PHONY: openapi
openapi:
	cd services && go run ./monitor/cmd/openapi -output ./monitor/docs/openapi.json -yaml-output ./monitor/docs/openapi.yaml
	cd web && npm run api:types

.PHONY: test
test:
	cd services && go test $(ALL_GO_PKGS)
	cd services && go build -o /dev/null ./cmd/allinone
	cd web && npm run lint && npm run lint:i18n && npm test && npm run build
	node --test tests/openapi-contract.test.mjs

.PHONY: lint
lint:
	cd services && go vet $(ALL_GO_PKGS)
	@if command -v golangci-lint >/dev/null 2>&1; then \
		cd services && golangci-lint run $(ALL_GO_PKGS); \
	else \
		echo "golangci-lint not installed (skipping; install via https://golangci-lint.run)"; \
	fi
	cd web && npm run lint && npm run lint:i18n

.PHONY: smoke-api
smoke-api:
	npm run smoke:api

.PHONY: db-import
db-import:
	cd services/monitor && $(MAKE) db-import

.PHONY: migrate-up
migrate-up:
	cd services/migrator && $(MAKE) migrate-up

.PHONY: migrate-status
migrate-status:
	cd services/migrator && $(MAKE) migrate-status

.PHONY: migrate-down
migrate-down:
	cd services/migrator && $(MAKE) migrate-down

.PHONY: migrate-create
migrate-create:
	cd services/migrator && $(MAKE) migrate-create MIGRATION_NAME=$(or $(NAME),change_name)

.PHONY: api-contract
api-contract: openapi

.PHONY: status
status:
	@node scripts/dev-status.mjs

.PHONY: logs
logs:
	@node scripts/dev-logs.mjs
