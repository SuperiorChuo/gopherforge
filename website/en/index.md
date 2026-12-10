---
layout: home
pageClass: gopherforge-home

hero:
  name: GopherForge
  text: Open-Source Go Microservices & Horizontal Engines Scaffold
  tagline: Dual-mode architecture (12 microservices or high-density allinone-core) + React 19 Liquid Glass console — delivering 7 core platform services and 5 pluggable horizontal engines (AI Agent Infra, BPM, FreeSWITCH CC, IM, Ticket).
  actions:
    - theme: brand
      text: Get Started in 15 Minutes
      link: /en/guide/getting-started
    - theme: alt
      text: Explore Live Demo
      link: https://superiorchuo.github.io/gopherforge/
    - theme: alt
      text: GitHub
      link: https://github.com/SuperiorChuo/gopherforge

features:
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m12 3 8 4.5v9L12 21l-8-4.5v-9L12 3Z"/><path d="m8.5 9.2 3.5 2 3.5-2M12 11.2V16"/></svg>'
    title: AI Agent Infra & 5 horizontal engines
    details: OpenAI-compatible gateway, multi-model circuit-breaking router, Hybrid RAG and MCP tools — paired with parallel/AI BPM workflows, persistent WebPhone CC, real-time IM and business-hours SLA ticketing.
    link: /en/guide/architecture
    linkText: Explore the boundaries
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m13 2-8 11h6l-1 9 9-12h-6V2Z"/></svg>'
    title: Dual-mode core & zero-502 rollouts
    details: Run as 12 services or consolidate the 6 core domains into 2×HA allinone-core (-80% core containers, -65% RSS, zero ForwardAuth hop via L1 cache) with 5s pre-drain + 1s Traefik active probes.
    link: /en/reference/deployment
    linkText: Explore dual-mode deploy
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M6 3h12v5H6zM4 16h6v5H4zM14 16h6v5h-6zM12 8v4M7 16v-4h10v4"/></svg>'
    title: Lightweight workflow engine
    details: Native Go approval engine for joint, any-one and sequential flows, branches, timeouts and no-code forms — secured via the gateway auth-chain.
    link: /en/modules/bpm
    linkText: Explore workflows
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 5h16v14H4zM8 9l2 2-2 2M12 15h4"/></svg>'
    title: Liquid Glass UI, GraphCanvas & Mobile /m
    details: React 19 + Ant Design 6 Liquid Glass UI with GraphCanvas (HR Org Chart, Gateway Topology, Permission Trace, IVR Flow), Cmd+K search, multi-tab bar, codegen and full /m mobile console.
    link: /en/modules/codegen
    linkText: View codegen
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 21V8l8-5 8 5v13M8 21v-7h8v7M8 10h.01M12 10h.01M16 10h.01"/></svg>'
    title: Multi-tenant safety & edge TLS
    details: Row-level tenant_id isolation, permission packages, OAuth2/OIDC RS256 server and ACME HTTP-01 edge TLS lifecycle with Traefik hot reload.
    link: /en/modules/tenant
    linkText: Understand tenancy & security
  - icon: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 19V9M10 19V5M16 19v-7M22 19V3M2 19h22"/></svg>'
    title: Gateway governance & observability
    details: Traefik route policy publish/rollback, QPS/5xx/P99 charts and alert replay alongside Prometheus/Grafana, Loki and optional OTel tracing.
    link: /en/modules/observability
    linkText: View gateway & metrics
---
