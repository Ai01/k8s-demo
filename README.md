# k8s-demo —— 微服务 + 稳定性 + 可观测性演示项目

一个完整的分布式系统演示项目：**服务发现、消息队列、Go 微服务、React 前端、MySQL、Redis 缓存、Docker/K8s 部署、限流、容灾熔断、全链路 Trace、基础监控、API 网关**。

每个组件一个独立 git 仓库（代码高内聚、低耦合），由 [deploy](./deploy) 统一编排拉起。

## 架构总览

```
                        ┌──────────────────────────┐
                        │   web (React, :8000)      │
                        │   nginx → /api → gateway  │
                        └────────────┬─────────────┘
                                     │
                        ┌────────────▼─────────────┐
                        │  gateway (API 网关, :8080) │
                        │  限流 │ 熔断 │ 服务发现 │ 透传 Trace │ 指标 │ JWT 校验
                        └───────┬─────────┬────────┘
                                │         │
                     Consul 注册/发现      │
                                │         │
              ┌─────────────────▼─┐   ┌───▼────────────────┐
              │  auth-service     │   │  audit-service      │
              │  (:8081)          │   │  (:8082)            │
              │  登录/注册/JWT     │   │  消费 MQ → 写审计日志 │
              └──────┬───────────┘   └───────▲─────────────┘
                     │ 发布事件               │ 订阅事件
              ┌──────▼───────────┐   ┌───────┴─────────────┐
              │  RabbitMQ         │   │  user.events (topic) │
              │  user.login       │   │  audit.user.login    │
              └──────────────────┘   └─────────────────────┘

基础设施：MySQL :3306 │ Redis :6379 │ Consul :8500 │ RabbitMQ :15672
可观测性：Jaeger :16686 │ Prometheus :9090 │ Grafana :3000 │ node-exporter :9100 │ cadvisor :18080
```

核心链路：**React 登录 → 网关限流/熔断 → auth-service（Consul 服务发现、MySQL 认证、Redis 限流+Token、JWT）→ 发布 MQ 事件 → audit-service 消费写审计日志**，全程 W3C `traceparent` 跨 HTTP 与 MQ 传播，Jaeger 串联全链路；Prometheus 采集全部指标，Grafana 看板可视监控。

## 仓库地图（各为独立 git 仓库）

| 仓库 | 职责 | 技术栈 |
| --- | --- | --- |
| [gateway](./gateway) | API 网关：IP 限流、熔断器、Consul 服务发现+直连降级、JWT 校验、反向代理、Trace/指标 | Go 1.25 (stdlib) |
| [auth-service](./auth-service) | 用户登录/注册：双层限流（内存+Redis 滑动窗口）、JWT+jti 吊销、MySQL、事件发布 | Go 1.25 |
| [audit-service](./audit-service) | 消费 RabbitMQ 登录事件写审计日志：毒消息丢弃、持久化失败重入队、跨 MQ Trace | Go 1.25 |
| [web](./web) | React SPA：登录/注册/审计面板，axios 拦截器自动携带 Bearer | React + Vite + TS |
| [deploy](./deploy) | Docker Compose 编排 + K8s manifests（HPA/探针/PVC/Ingress）+ Makefile | Docker / kustomize |
| [observability](./observability) | Prometheus 抓取/告警 + Grafana 数据源与看板 | YAML / Grafana JSON |

## 快速开始

```bash
# 一键拉起全部服务（构建 + 启动）
cd deploy
docker compose up -d --build

# 查看状态 / 日志
docker compose ps
docker compose logs -f gateway
```

启动完成后访问：

| 服务 | 地址 | 说明 |
| --- | --- | --- |
| Web 前端 | http://localhost:8000 | 注册/登录/审计面板 |
| API 网关 | http://localhost:8080 | REST API 入口 |
| Jaeger | http://localhost:16686 | 全链路 Trace |
| Grafana | http://localhost:3000 | 监控看板（admin/admin） |
| Prometheus | http://localhost:9090 | 指标查询/告警 |
| Consul | http://localhost:8500 | 服务注册发现 |
| RabbitMQ | http://localhost:15672 | 管理台（guest/guest） |

演示账号：`admin / admin123`（首次启动自动播种）。

## 演示走查

1. **注册登录**：Web 页注册新用户或直接用 admin 登录，成功后显示 Trace ID。
2. **全链路 Trace**：Jaeger 中按服务 `gateway` 搜索，可见 gateway → auth-service 的 HTTP 调用与 auth-service → audit-service 的 MQ 异步消费在同一 Trace 中。
3. **消息队列**：登录后 RabbitMQ 管理台可见 `user.events` 交换机与 `audit.user.login` 队列的出入消息；Web 审计面板可查看到审计日志（含 trace_id/source_ip）。
4. **监控**：Grafana 的 k8s-demo 服务监控与基础设施看板实时展示 QPS/延迟/错误率/熔断/登录/MQ/主机资源。
5. **限流（429）**：同一 IP 高频登录触发网关限流或 auth-service 的 Redis 滑动窗口限流，返回 429，`rate_limit_rejected_total` 与 `login_total{result="ratelimited"}` 递增。
6. **容灾熔断（503）**：`docker compose stop auth-service` 后继续请求，网关熔断器（错误率>50%）打开返回 503，`circuit_breaker_state` 变 2；恢复服务后自动半开探测。
7. **伸缩**：`docker compose up -d --scale gateway=3` 多副本经网关负载均衡；K8s 部署下由 HPA 自动伸缩（见 deploy/k8s）。

## 稳定性与可观测性能力

- **限流**：网关每客户端 IP 令牌桶（`golang.org/x/time/rate`）+ auth-service 内存全局桶 + Redis 滑动窗口双保险，Redis 故障 fail-open。
- **熔断**：网关每上游滑动窗口统计，错误率 >50% 且样本 ≥10 触发 OPEN 10s，半开放行探测。
- **服务发现**：Consul 健康查询 + 10s 缓存轮询，故障时降级直连地址，注册失败 best-effort 不影响启动。
- **容灾**：MQ 发布失败不阻塞登录（异步 goroutine + 告警）；MQ 消费毒消息丢弃、DB 持久化失败重入队并自动重建 channel。
- **全链路 Trace**：OpenTelemetry OTLP → Jaeger；`traceparent` 经 HTTP header 与 RabbitMQ message header 跨同步/异步传播。
- **监控告警**：Prometheus 抓取 6 个 target，告警规则覆盖服务宕机/5xx/限流/熔断/登录失败/MQ/主机资源；Grafana 2 个看板自动导入。

## 在 Kubernetes 中部署

```bash
cd deploy/k8s
kubectl apply -k .
```

提供 namespace、Secret（MySQL 密码/JWT）、MySQL StatefulSet+PVC、Redis/RabbitMQ/Consul/Jaeger、应用 Deployment（含探针与 HPA 2-5 副本）、Ingress（域名访问，含一键配置 hosts 的脚本）。

域名访问一览（minikube 一键配置 hosts，幂等可重复执行）：

```bash
cd deploy
./setup-hosts.sh        # 自动获取 minikube IP，写入全部 Ingress 域名到 /etc/hosts
./setup-hosts.sh -n     # dry-run，仅预览将写入的内容
```

脚本会先删除旧的 `k8s-demo.local` 域名行再追加，minikube IP 变化后重跑一次即可，不会产生重复行。也可用 `make hosts`（在 deploy 目录下）执行。

| 域名 | 服务 |
| --- | --- |
| http://k8s-demo.local | Web 前端（`/api` 走网关） |
| http://jaeger.k8s-demo.local | Jaeger 全链路 Trace |
| http://consul.k8s-demo.local | Consul 服务发现 UI |
| http://rabbitmq.k8s-demo.local | RabbitMQ 管理台（guest/guest） |
| http://prometheus.k8s-demo.local | Prometheus 指标与告警 |
| http://grafana.k8s-demo.local | Grafana 监控看板（admin/admin） |

详见 [deploy/README.md](./deploy/README.md)。

## 目录结构

```
k8s-demo/
├── gateway/          # 独立仓：API 网关
├── auth-service/     # 独立仓：用户登录服务
├── audit-service/    # 独立仓：审计消费服务
├── web/              # 独立仓：React 前端
├── deploy/           # 独立仓：compose + k8s + Makefile
├── observability/    # 独立仓：Prometheus + Grafana
└── README.md         # 本文件（导航仓）
```
