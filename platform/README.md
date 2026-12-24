# 公共底座（platform）

与具体部署环境解耦、可跨 Compose / Swarm / Kubernetes 复用的基础设施、可观测与云原生编排资产。

| 路径 | 说明 |
|------|------|
| `deploy/` | Prometheus / Grafana / Alertmanager / Loki / OpenTelemetry 可观测配置与告警规则 |
| `deploy/helm/go-admin-kit/` | 官方企业级双模（`allinone` / `microservices`）Kubernetes Helm Chart、`values-prod.yaml`、`templates/grpc-mtls.yaml` 与 [`README.md`](deploy/helm/go-admin-kit/README.md) |
| `deploy/k8s/im-edge/` | IM L 档百万连接边缘层（Centrifugo / `im-logic` / `im-sink`）Kubernetes 编排清单 |

Compose / Swarm 编排通过相对路径引用 `../platform/deploy/`，本目录**不**放置业务微服务源码。
