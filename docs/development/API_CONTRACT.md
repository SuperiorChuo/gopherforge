# API 契约与 OpenAPI 3.1 工作流

GopherForge 采用**单一全平台聚合 OpenAPI 3.1.0 契约**（源码真源位于 `microservices/services/monitor/docs/openapi.json` 及 `openapi.yaml`），统一覆盖全部 **12 个微服务**（`v2.5.0` 共 **697 条路径 / 864 个操作 / 13 个领域标签 / 1,452 个组件 Schema**，100% 强类型 `200` 响应、0 无类型请求体、0 悬空 `$ref`），并自动导出前端强类型声明 `microservices/web/src/api/generated/schema.d.ts`。

## 常用命令（在 `microservices/` 下执行）

```bash
npm run openapi       # 聚合生成 services/monitor/docs/openapi.json 与 openapi.yaml
npm run api:types     # 生成 web/src/api/generated/schema.d.ts
npm run api:contract  # 串联执行 openapi + api:types
npm run test:contract # 校验全量契约覆盖率、无漂移与类型完整性
```

CI 与提交前漂移校验：

```bash
git diff --exit-code -- services/monitor/docs/openapi.json services/monitor/docs/openapi.yaml
git diff --exit-code -- web/src/api/generated/schema.d.ts
```

## 查阅入口

- **在线 Scalar 交互参考**：https://superiorchuo.github.io/gopherforge/docs/api-reference.html（直读 `main` 分支 `openapi.json`，零拷贝不漂移）
- **控制台内置文档**：`/system/api-docs` 或网关 `GET /api/v1/docs` / `GET /api/v1/openapi.json`
- **完整规范与前后端协作指南**：[API 参考文档](https://superiorchuo.github.io/gopherforge/docs/reference/api.html) · [产品边界](../PRODUCT_LINES.md)
