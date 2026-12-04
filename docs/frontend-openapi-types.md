# 前端 OpenAPI 类型管线：现状与策略（2026-08 决策）

## 结论

**承认现状（方向 B）**：前端 API 层保持「手写 TS 类型」为默认模式；
`api/generated/schema.d.ts` 仅作为 monitor 服务契约的漂移哨兵保留，
不向全部服务推广生成管线。

## 现状事实

- `web/src/api/generated/schema.d.ts` 由 `npm run api:types`
  （`microservices/scripts/generate-openapi-types.mjs`）从
  `services/monitor/docs/openapi.json` 生成，覆盖 health / monitor /
  metrics 等 monitor 面。
- 全前端唯一消费者是 `web/src/api/system/webhook.ts`。
- 契约防漂移由 `microservices/tests/openapi-contract.test.mjs` 保证：
  - 断言 monitor openapi.json 暴露健康/监控/指标路由；
  - generated 文件存在时做 shape 级校验。

## 为什么不推广（方向 A 否决理由）

1. 单人维护的 monorepo，手写类型层已稳定运行于 160+ 页面，与后端
   struct 对齐的错误面小且由接口联调兜底。
2. 全量生成的收益集中在多消费方契约面，而当前只有 webhook 一个消费点，
   推广成本（每服务维护 spec + 重生成 + 类型命名适配）远大于收益。
3. monitor 面已有生成物 + 测试双保险，真正需要机器约束的地方已覆盖。

## 后续约定

- 新服务如需暴露给第三方的强契约 API（如 webhook 这类开放集成面），
  参照 monitor 先例：补 openapi.json + 走 generate-openapi-types 扩展
  （当前脚本单源，扩展时需重构为多源）。
- 普通后台管理页不引入生成类型；修改 API 时同步手写前端类型即可。
