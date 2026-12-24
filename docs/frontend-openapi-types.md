# 前端 OpenAPI 强类型契约管线（`v2.5.0` 现行规范）

> 历史背景：2026-08 初期仅对 `monitor` 服务生成过局部类型哨兵；自 `v2.3.0`–`v2.5.0` 起，全平台 12 个微服务已全部收口为 **100% 强类型聚合 OpenAPI 3.1.0 契约**，前端类型管线已升级为全平台标准流程。

## 当前真源与产出

- **后端聚合契约**：`microservices/services/monitor/docs/openapi.json`（由 `npm run openapi` 聚合全部 12 个 Go 服务路由与强 DTO，当前包含 **697 路径 / 864 操作 / 13 标签 / 1,452 Schema**）。
- **前端生成类型**：`microservices/web/src/api/generated/schema.d.ts`（由 `npm run api:types` 调用 `microservices/scripts/generate-openapi-types.mjs` 生成，提供 `Schema<'...'>` 辅助泛型）。
- **自动化漂移门禁**：CI 与 `bash scripts/verify-product.sh contract` 强制执行 `microservices/tests/openapi-contract.test.mjs` 与 Go `coverage_test.go`——任何路由或 DTO 变动若未同步重新生成 `openapi.json` 与 `schema.d.ts`，将直接阻断合并。

## 开发者日常约定

1. **新增或修改后端接口**：在 Go Handler / DTO 补齐强类型注解后，在 `microservices/` 执行 `npm run api:contract` 同步刷新 `openapi.json` 与 `schema.d.ts`。
2. **前端消费方式**：在 `microservices/web/src/api/<domain>/` 中优先通过 `import type { Schema } from '@/api/generated/schema'` 引用后端 DTO 类型，避免手写与后端字段名漂移；页面本地表单态与纯前端 UI 视图类型仍保持局部定义。
3. **验证命令**：

```bash
cd microservices
npm run api:contract
npm run test:contract
cd web && npm run build
```

详见文档站：[请求层与 API 封装](https://superiorchuo.github.io/gopherforge/docs/frontend/request.html) · [测试、Lint 与 OpenAPI 契约](https://superiorchuo.github.io/gopherforge/docs/guide/testing-contracts.html)。
