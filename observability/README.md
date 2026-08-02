# observability —— 监控与可观测性配置

独立监控仓库：Prometheus 抓取与告警规则、Grafana 数据源与看板。

> 本仓库不包含可执行代码，仅提供配置。由 [deploy](../deploy) 的 `docker-compose.yml`
> 通过相对路径 `../observability` 挂载进 Prometheus / Grafana 容器。

## 目录结构

```
observability/
├── prometheus/
│   ├── prometheus.yml          # 抓取配置：gateway/auth-service/audit-service + node-exporter/cadvisor/prometheus
│   └── alerts.yml              # 告警规则：服务宕机、5xx 错误率、限流拒绝、熔断、登录失败、MQ 异常、主机资源
├── grafana/
│   ├── provisioning/
│   │   ├── datasources/prometheus.yml   # Prometheus 数据源（uid=prometheus）
│   │   └── dashboards/dashboards.yml    # 看板自动导入（folder=k8s-demo）
│   └── dashboards/
│       ├── k8s-demo-services.json       # 服务监控看板
│       └── infra.json                   # 基础设施监控看板（主机 + 容器）
└── README.md
```

## Prometheus

- 抓取目标（compose 网络内地址）：

| Job | 目标 | 指标 |
| --- | --- | --- |
| gateway | `gateway:8080/metrics` | 请求量/延迟、限流拒绝、熔断状态、上游失败 |
| auth-service | `auth-service:8081/metrics` | 登录/注册、DB 错误、MQ 发布 |
| audit-service | `audit-service:8082/metrics` | MQ 消费、审计写入、API 错误 |
| node-exporter | `node-exporter:9100/metrics` | 主机 CPU/内存/磁盘/网络 |
| cadvisor | `cadvisor:8080/metrics` | 容器 CPU/内存 |
| prometheus | `localhost:9090/metrics` | Prometheus 自身 |

- 抓取间隔 15s，告警评估间隔 15s。

### 告警规则摘要（alerts.yml）

| 告警 | 表达式要点 | 严重级别 |
| --- | --- | --- |
| ServiceDown | `up == 0`（应用服务，持续 1m） | critical |
| NodeExporterDown | `up{job=node-exporter} == 0` | critical |
| HighErrorRate | 5xx 占比 > 10%（持续 2m） | warning |
| HighRateLimitRejections | 限流拒绝 > 5/s（持续 2m） | warning |
| CircuitBreakerOpen | `circuit_breaker_state == 2`（持续 30s） | critical |
| CircuitBreakerHalfOpen | 半开持续 5m | warning |
| HighLoginFailures | 登录失败 > 2/s（持续 5m） | warning |
| MQPublishFailures / MQConsumeErrors | MQ 发布/消费错误 | warning |
| HighHostCPU / HighHostMemory / HostDiskAlmostFull | 主机资源超限（持续 10m） | warning |
| ContainerHighCPU | 容器 CPU > 80%（持续 10m） | warning |

## Grafana

- 登录：`http://localhost:3000`，默认账号 `admin/admin`（密码可用 `.env` 的 `GRAFANA_PASSWORD` 覆盖）。
- 数据源与两个看板由 provisioning 自动加载，无需手工导入。
- 看板：
  - **k8s-demo 服务监控**：QPS、P95/P99 延迟、5xx 错误率、熔断器状态、限流/上游失败、登录/注册、MQ 发布与消费、审计写入。
  - **k8s-demo 基础设施监控**：主机 CPU/内存/磁盘/网络、容器 CPU/内存、容器数量。

## 在 Kubernetes 中

K8s 部署（见 [deploy/k8s](../deploy/k8s/)）已包含 Prometheus / Grafana 的 Deployment、PVC、
Service 与 Ingress 域名（`prometheus.k8s-demo.local` / `grafana.k8s-demo.local`）。

因 kustomize 的 `configMapGenerator` 无法引用上级目录，本仓库配置在
[deploy/k8s/monitoring/](../deploy/k8s/monitoring/) 下有同步副本，由 kustomization.yaml 打包为
ConfigMap 注入；K8s 版 `prometheus.yml` 的抓取 targets 为 Service DNS 名（与 compose 一致），
并移除了未部署的 node-exporter/cadvisor。修改配置时请同步两处。
