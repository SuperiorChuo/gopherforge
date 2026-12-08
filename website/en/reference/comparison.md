# Choosing a platform

GopherForge includes 16 Go API services, standalone `migrator`, an embedded AI worker and the React 19 console with clear separation between the platform core and pluggable business domains. The call-center media stack (`freeswitch-cc/`) runs separately. See the [v1.0.0 release notes](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.0.0).

It suits Go + React teams seeking RBAC, tenancy, audit and monitoring alongside AI, CRM, messaging, payment and ticket implementations. You remain responsible for multi-service operations, provider configuration, upgrade rehearsals and production capacity.

Reconsider the fit if you need a small monolith, require Vue/MySQL, or expect real payments, SMS and telephone calls without provider accounts.

## Comparison sources

Check current architecture, licenses, maintenance, migrations and required business functionality directly:

- [gin-vue-admin](https://github.com/flipped-aurora/gin-vue-admin)
- [go-admin](https://github.com/go-admin-team/go-admin)
- [RuoYi-Cloud](https://gitee.com/y_project/RuoYi-Cloud)
- [Simple Admin](https://github.com/suyuan32/simple-admin-core)

See [Architecture](/en/guide/architecture) and [Deployment](/en/reference/deployment). The [online demo](https://superiorchuo.github.io/gopherforge/) uses mock data and is not a production acceptance environment.
