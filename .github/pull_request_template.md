## 变更说明

请说明这次 PR 解决的问题、主要改动和影响范围。涉及子域时标明 **核心底座（`microservices/`）** / **媒体栈（`freeswitch-cc/`）** / **Helm 与运维（`platform/`）** / **文档站（`website/`）**。

## 变更类型

- [ ] 功能新增
- [ ] Bug 修复
- [ ] 文档更新
- [ ] 测试补充
- [ ] 工程配置或依赖更新
- [ ] 重构或性能优化

## 验证

按改动范围勾选：

**后端与契约（`microservices/`）**

- [ ] `cd microservices/services/<svc> && go test -race ./... && go vet ./...`
- [ ] `cd microservices && npm run test:smoke:unit && npm run test:contract && npm run test:compose:config`
- [ ] 接口/DTO 变动时：`cd microservices && npm run api:contract` 且 `git diff --exit-code -- services/monitor/docs/openapi.json`
- [ ] 栈已启动时：`cd microservices && API_BASE_URL=http://127.0.0.1:8000/api/v1 npm run smoke:api`

**前端（`microservices/web/`）**

- [ ] `cd microservices/web && npm run lint && npm run build && npm test`

**文档站与 Helm（`website/` / `platform/deploy/helm/`）**

- [ ] `cd website && npm test`（必要时加 `npm run test:browser`）
- [ ] `python3 -m unittest scripts/tests/test_helm_chart.py`
- [ ] `python3 scripts/check-repo-guards.py`

## 数据库、配置和安全影响

- [ ] 不涉及数据库变更（如涉及：确认新增 forward-only SQL 未改动 `000001`–`000018` 冻结基线）
- [ ] 不涉及配置项或 Helm `values.yaml` 变更
- [ ] 不涉及权限码、菜单种子或 `platformOnlyPermissionPrefixes`
- [ ] 不涉及认证、授权、RLS 隔离（`dbscope`）、上传或安全策略

如有涉及，请说明迁移方式、兼容性和回滚方式。

## 截图

涉及 UI 或文档站视觉变更时请附上截图，或说明无需截图的原因。
