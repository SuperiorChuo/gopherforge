---
layout: home
pageClass: gopherforge-home

hero:
  name: GopherForge
  text: 开源 Go 微服务管理与运营中台
  tagline: 双模架构（经典 16 微服务 / 高密度 allinone-core）+ React 19 液态玻璃管理台，交付 RBAC、多租户、OAuth2/OIDC、审批流、Traefik 零停机治理与可插拔业务域。
  actions:
    - theme: brand
      text: 15 分钟快速上手
      link: /guide/getting-started
    - theme: alt
      text: 在线体验 Demo
      link: https://superiorchuo.github.io/gopherforge/
    - theme: alt
      text: GitHub
      link: https://github.com/SuperiorChuo/gopherforge

features:
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m12 3 8 4.5v9L12 21l-8-4.5v-9L12 3Z"/><path d="m8.5 9.2 3.5 2 3.5-2M12 11.2V16"/></svg>'
    title: 底座与业务域清晰分层
    details: 平台底座与 AI、IM、呼叫中心、CRM、公众号、工单、可见度、支付（mock）松耦合解耦；Experimental 与外部依赖边界明确。
    link: /guide/architecture
    linkText: 查看架构边界
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m13 2-8 11h6l-1 9 9-12h-6V2Z"/></svg>'
    title: 双模高密度部署与真·零停机
    details: 支持经典 16 微服务或 6 核合一 allinone-core（容器 -80%、内存 -65%、L1 缓存免 ForwardAuth 跳）；5s 优雅排空 + Traefik 1s 探活实现零 502 滚动发布。
    link: /reference/deployment
    linkText: 查看双模部署
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M6 3h12v5H6zM4 16h6v5H4zM14 16h6v5h-6zM12 8v4M7 16v-4h10v4"/></svg>'
    title: 轻量审批流引擎
    details: 自研 Go 引擎：会签、或签、依次审批、条件分支、超时动作与零代码表单，统一走网关 auth-chain 鉴权。
    link: /modules/bpm
    linkText: 探索审批流
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 5h16v14H4zM8 9l2 2-2 2M12 15h4"/></svg>'
    title: 液态玻璃前端与代码生成器
    details: 单表、树表与主子表一键生成前后端代码；React 19 + Ant Design 6 升级 Dinggao 液态玻璃光学质感、双主题、静态 9 级预压缩与纯前端演示模式。
    link: /modules/codegen
    linkText: 查看生成能力
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 21V8l8-5 8 5v13M8 21v-7h8v7M8 10h.01M12 10h.01M16 10h.01"/></svg>'
    title: 多租户安全与边缘 TLS
    details: 行级 tenant_id 隔离、套餐权限包、OAuth2/OIDC 服务端与 ACME HTTP-01 边缘 TLS 自动签发和 Traefik 热加载。
    link: /modules/tenant
    linkText: 了解租户与安全
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 19V9M10 19V5M16 19v-7M22 19V3M2 19h22"/></svg>'
    title: 网关治理与全栈可观测
    details: Traefik 路由策略发布/回滚、QPS/5xx/P99 监控与告警回放，配合 Prometheus/Grafana、Loki 与可选 OTel 追踪。
    link: /modules/observability
    linkText: 查看网关与监控
---
