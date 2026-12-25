# GopherForge IM SDK Monorepo（`v2.5.0`）

统一支持 **Web / React / 访客嵌入组件 / 小程序（微信·支付宝·UniApp） / iOS (Swift) / Android (Kotlin)** 六端接入，共用 **Protocol v2** 信封、一次性防重放 WS 票据握手、断线 `sync(after_seq)` 零丢消息补偿、幂等发件箱，以及 S/M 档内置 WS（`/im/ws?v=2`）与 L 档 Centrifugo 边缘网关透明切换。

## 工作区与包结构

TypeScript 包通过 `pnpm-workspace.yaml`（`packages/*`）组织，原生移动端位于 `native/`：

| 包 / 目录 | 标识 / 版本 | 目标端 | 核心能力与主要导出 |
| :--- | :--- | :--- | :--- |
| `packages/core` | `@gopherforge/im-sdk-core` (`2.0.0`) | 全平台 TS/JS 运行时 | `createClient`、`ImClient`、`ConversationHandle`、`AutoRealtimeTransport`（`BuiltinWebSocketTransport` + `CentrifugoTransport`）、`MessageOutbox`（指数退避全抖动重连与幂等重试）、`ConversationStore`、Protocol v2 编解码、富消息（编辑/引用/表情/送达与已读游标/@提及）、WebRTC `call.*` 信令 |
| `packages/react` | `@gopherforge/im-sdk-react` (`2.0.0`) | 坐席台 / Web React 18+ | `useImClient`、`useImConversation` Hooks（含 `botStream`、`peerTyping`、`readCursor`、`send`/`retry`/`discard`/`sync`） |
| `packages/widget` | `@gopherforge/im-widget` (`2.0.0`) | 官网嵌入访客组件 | `mountWidget`；经 `scripts/build.mjs` 打包为 IIFE 产物 `microservices/services/im/web-widget/widget-frame.js`（由 `frame.html` 加载），支持引用回复、消息编辑、表情回应、送达/已读双勾、通话升级 |
| `packages/miniprogram` | `@gopherforge/im-sdk-miniprogram` (`1.0.0`) | 微信 / 支付宝 / UniApp 小程序 | `createMiniProgramImClient`、`createMiniProgramWebSocketFactory`、`createMiniProgramStorage`；桥接 `wx.connectSocket`、`wx.getStorageSync/setStorageSync/removeStorageSync`、`wx.onAppShow`、`wx.onNetworkStatusChange` |
| `native/ios` | `GopherForgeIM`（Swift 5.9 SPM） | iOS 15+ / macOS 13+ | `GopherForgeIMClient`；零三方依赖 `URLSessionWebSocketTask` Protocol v2 客户端、一次性票据、25s 心跳、全抖动退避、`sync(after_seq)`、幂等发件箱、WebRTC `call.*` 与 APNs 设备注册（`POST /api/v1/im/push/devices`） |
| `native/android` | `com.gopherforge.im`（Kotlin 2.0 / Gradle） | Android API 24+ / JVM | `GopherForgeIMClient`；基于 OkHttp 4.12 WebSocket 的 Protocol v2 客户端、一次性票据、25s Ping、`sync(after_seq)`、幂等发件箱、WebRTC `call.*` 与 FCM 设备注册（`POST /api/v1/im/push/devices`） |

## Protocol v2 约定

- **统一信封**：`{ v: 2, type, id, request_id?, conv?, seq?, ts, data? }`（解码器同时向后兼容 v1 帧）。
- **防重放握手**：坐席端与访客端先换取 Redis 一次性短票据（`/api/v1/im/ws/ticket` 或 `/api/v1/im/visitor/ws/ticket`），再连接 `/im/ws?v=2&ticket=...` 或 Centrifugo 边缘端点。
- **零丢消息补偿**：按会话维护 `lastSeq`，检测到序号空洞、断线重连或服务端 `server.resync` 时自动分页执行 `sync(after_seq)`，并通过 `client_msg_id` 保证发件箱重试严格幂等。

## 构建与测试

> 依赖要求：Node.js 22.6+（支持 `--experimental-strip-types`）；执行 `npm run build` 前需已安装 `microservices/web/node_modules`（`scripts/build.mjs` 复用其 Vite 打包 `widget-frame.js`）。

```bash
# 1. 同步 core/react 源码到 microservices/web/src/lib/im-sdk/ 并打包 widget-frame.js
cd microservices/sdk/im
npm run build

# 2. 运行 core + miniprogram 单元测试（Node 原生测试运行器）
npm test

# 3. 推荐：在 microservices/ 一并执行 SDK 单测 + web/src/lib/im-sdk 与 widget-frame.js 零漂移校验
cd ../..
npm run test:im-sdk
```

原生客户端编译（按目标平台工具链执行）：

```bash
# iOS / macOS (Swift Package Manager)
cd microservices/sdk/im/native/ios && swift build

# Android / JVM (Gradle Kotlin 模块，使用本机 Gradle 或作为子模块引入宿主工程)
cd microservices/sdk/im/native/android && gradle build
```

更多服务端三档部署与环境变量说明见 [`microservices/services/im/README.md`](../../services/im/README.md)。
