GO := go
CONFIG_FILE ?= ./configs/config.yaml
MIGRATION_DIR ?= ../monitor/migrations
MIGRATION_NAME ?= change_name
MIGRATION_REHEARSAL_DB ?= go_admin_kit_migration_rehearsal

.PHONY: migrate-up migrate-status migrate-down migrate-rollback migrate-redo migrate-reset migrate-create migrate-rehearse

migrate-up:
	@$(GO) run ./cmd/migrate -config $(CONFIG_FILE) -dir $(MIGRATION_DIR) up

migrate-status:
	@$(GO) run ./cmd/migrate -config $(CONFIG_FILE) -dir $(MIGRATION_DIR) status

migrate-down:
	@$(GO) run ./cmd/migrate -config $(CONFIG_FILE) -dir $(MIGRATION_DIR) down

migrate-rollback:
	@$(GO) run ./cmd/migrate -config $(CONFIG_FILE) -dir $(MIGRATION_DIR) down-to $(or $(STEP),1)

migrate-redo:
	@$(GO) run ./cmd/migrate -config $(CONFIG_FILE) -dir $(MIGRATION_DIR) redo

migrate-reset:
	@$(GO) run ./cmd/migrate -config $(CONFIG_FILE) -dir $(MIGRATION_DIR) reset

migrate-create:
	@$(GO) run ./cmd/migrate -dir $(MIGRATION_DIR) create $(MIGRATION_NAME) sql

migrate-rehearse:
	@$(GO) run ./cmd/migration-rehearsal -config $(CONFIG_FILE) -dir $(MIGRATION_DIR) -database $(MIGRATION_REHEARSAL_DB)
