# K8s + RPC 分布式系统架构

```mermaid
flowchart TB
    subgraph External["外部流量层 [南北向]"]
        Client["浏览器 / 移动端 / 第三方"]
        Ingress["Ingress / LoadBalancer<br/>(nginx / ALB)"]
        Gateway["API Gateway<br/>APISIX / Kong / 自研<br/>JWT鉴权·限流·协议转换·灰度"]
        Client -->|"HTTPS"| Ingress -->|"域名路由"| Gateway
    end

    subgraph K8s["K8s 集群"]
        subgraph Core["业务服务层 [东西向 RPC]"]
            Registry["注册中心<br/>Nacos / etcd / Consul"]
            Config["配置中心<br/>Apollo / K8s ConfigMap"]
            SvcA["业务服务 A<br/>(Kitex / gRPC)"]
            SvcB["业务服务 B<br/>(Kitex / gRPC)"]
            MQ["消息队列<br/>Kafka / RabbitMQ"]

            SvcA <-->|"RPC 调用<br/>超时/重试/熔断内建"| SvcB
            SvcA -->|"异步事件"| MQ
            SvcB -->|"异步消费"| MQ
            SvcA -.->|"注册/心跳"| Registry
            SvcB -.->|"注册/心跳"| Registry
            SvcA -.->|"拉取配置"| Config
            SvcB -.->|"拉取配置"| Config
            Gateway -->|"gRPC/HTTP"| SvcA
        end

        subgraph Data["数据层"]
            DB[("存储<br/>MySQL / PostgreSQL<br/>StatefulSet + PVC")]
            Cache[("缓存<br/>Redis")]
            SvcA --> DB
            SvcB --> DB
            SvcA --> Cache
            SvcB --> Cache
        end

        subgraph Observ["可观测层"]
            Prom["Prometheus<br/>指标采集"]
            Grafana["Grafana<br/>看板"]
            Trace["Jaeger / Tempo<br/>链路追踪"]
            Log["Loki / ELK<br/>日志"]
            Prom --> Grafana
        end

        subgraph Platform["K8s 平台组件（透明支撑）"]
            K8sSvc["Service（DNS + 负载均衡）"]
            HPA["HPA（弹性伸缩）"]
            PVC["PVC（持久化）"]
            Secret["ConfigMap / Secret"]
            NP["Namespace / NetworkPolicy"]
        end
    end

    Prom -.->|"抓取 metrics"| Gateway
    Prom -.->|"抓取 metrics"| SvcA
    Prom -.->|"抓取 metrics"| SvcB
    Trace -.->|"OTLP 上报"| SvcA
    Trace -.->|"OTLP 上报"| SvcB
```

## 图例说明

- 实线箭头 = 主数据流（HTTP/RPC/MQ）
- 虚线箭头 = 注册/配置/观测等旁路依赖
- **东西向**：服务间 RPC + 注册中心/配置中心/MQ
- **南北向**：Ingress → Gateway → 业务服务

## 必须组件清单

| 层级 | 组件 | 必须性 | 作用 |
| --- | --- | --- | --- |
| 流量入口 | Ingress / LB | 必须 | 域名、TLS、外部流量进集群 |
| API 网关 | APISIX / Kong / 自研 | 必须 | JWT 鉴权、限流、协议转换 |
| 注册中心 | Nacos / etcd / Consul | K8s 内可弱化 | RPC 服务发现；K8s 可用 Service DNS 替代 |
| 配置中心 | Apollo / K8s ConfigMap | 视规模 | 动态配置；小项目 ConfigMap 够用 |
| RPC 框架 | Kitex / gRPC | 必须 | 服务间调用、超时/重试/熔断内建 |
| 消息队列 | Kafka / RabbitMQ | 异步场景 | 解耦、削峰、事件驱动 |
| 存储 | MySQL / PG | 必须 | 持久化业务数据 |
| 缓存 | Redis | 视场景 | 热点/限流/会话 |
| 可观测性 | Prometheus + Grafana + Trace + Log | 必须 | 三支柱：指标、链路、日志 |
| K8s 平台 | Service / HPA / PVC / ConfigMap / Secret | 必须 | 运行、调度、弹性、配置 |

## 三个易混淆点

1. **注册中心在 K8s 里可省**：K8s Service DNS 天然提供"服务名→IP"，RPC 框架可直接用；裸机部署才必须注册中心。
2. **网关必须，但实现方式可变**：独立网关（APISIX）或 mesh 的 IngressGateway，功能都要存在。
3. **可观测三支柱必须**：没有指标/链路/日志，分布式系统出问题根本无法定位。
