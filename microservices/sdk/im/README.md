# GopherForge IM SDK Monorepo

统一支持 **Web / React / 访客嵌入组件 / 微信小程序 / iOS (Swift) / Android (Kotlin)** 六端接入，共用 Protocol v2 信封、断线 `sync(after_seq)` 零丢消息补偿、幂等发件箱，以及 S/M 档内置 WS 与 L 档 Centrifugo 边缘网关透明切换。

## 包结构

| 包 / 目录 | 目标端 | 核心能力 |
| :--- | :--- | :--- |
| `packages/core` (`@gopherforge/im-sdk-core`) | 全平台 TS/JS 运行时 | `AutoRealtimeTransport`（内置 WS + Centrifugo）、指数退避全抖动重连、`MessageOutbox`、`ConversationStore`、富消息（编辑/引用/表情/送达回执/@提及）、WebRTC 通话信令 |
| `packages/react` (`@gopherforge/im-sdk-react`) | 坐席台 / Web React | `useImClient` / `useConversation` Hooks |
| `packages/widget` (`@gopherforge/im-widget`) | 官网嵌入访客组件 | 零依赖构建至 `services/im/web-widget/widget-frame.js`，支持引用回复、消息编辑、表情回应、送达/已读双勾、通话升级 |
| `packages/miniprogram` (`@gopherforge/im-sdk-miniprogram`) | 微信 / 支付宝 / UniApp 小程序 | 桥接 `wx.connectSocket`、`wx.getStorageSync`、`wx.onAppShow`、`wx.onNetworkStatusChange` |
| `native/ios` (`GopherForgeIM`) | iOS 15+ / macOS 13+ (Swift SPM) | 零三方依赖 `URLSessionWebSocketTask` Protocol v2 客户端 + APNs 设备注册 |
| `native/android` (`com.gopherforge.im`) | Android API 24+ / JVM (Kotlin) | OkHttp WebSocket Protocol v2 客户端 + FCM 设备注册 |

## 构建与测试

```bash
cd microservices/sdk/im
npm run build   # 同步 core/react 到 web/src/lib/im-sdk 并打包 widget-frame.js
npm test        # 运行 core + miniprogram 单元测试
```
