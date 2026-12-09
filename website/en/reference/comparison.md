# Choosing a platform

GopherForge v2.0.0 is a clean **Go Microservices & Horizontal Engines Scaffold**: **12 Go API services** (7 platform core + 5 horizontal engines: AI Agent Infra, BPM, FreeSWITCH CC, IM, Ticket), standalone `migrator`, optional dual-mode `allinone-core`, embedded AI worker, React 19 Liquid Glass console, and a separate FreeSWITCH media stack (`freeswitch-cc/`). See the [v2.0.0 release notes](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.0.0).

It suits Go + React teams seeking RBAC, multi-tenancy, OAuth2/OIDC, audit, observability, and reusable AI/BPM/CC/IM/Ticket horizontal engines without vertical industry business baggage. You remain responsible for multi-service operations, provider configuration, upgrade rehearsals and production capacity.

Reconsider the fit if you need a small monolith, require Vue/MySQL, or expect live LLM, SMS, or telephone calls without external provider accounts.

## Comparison sources

Check current architecture, licenses, maintenance, migrations and required business functionality directly:

- [gin-vue-admin](https://github.com/flipped-aurora/gin-vue-admin)
- [go-admin](https://github.com/go-admin-team/go-admin)
- [RuoYi-Cloud](https://gitee.com/y_project/RuoYi-Cloud)
- [Simple Admin](https://github.com/suyuan32/simple-admin-core)

See [Architecture](/en/guide/architecture) and [Deployment](/en/reference/deployment). The [online demo](https://superiorchuo.github.io/gopherforge/) uses mock data and is not a production acceptance environment.
