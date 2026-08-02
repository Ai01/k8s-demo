# k8s-demo v1 服务架构问题清单

> 说明：本文件记录当前项目服务架构的评审问题。本项目是**演示项目**，部分问题是
> 刻意保留的教学设计（见"演示取舍"一节），其余为真实隐患，按优先级区分。

## 一、真实隐患（值得改）

### 🔴 高：审计消息无重试上限、无 DLQ

- 位置：[audit-service/internal/mq/consumer.go](file:///home/bhh/Desktop/k8s/k8s-demo/audit-service/internal/mq/consumer.go#L160-L166)
- 问题：持久化失败 `Nack(true)` 无限重入队，**没有次数上限**
- 影响：MySQL 持续宕机时消息永远无法投递到死信队列/DLQ；反复重入队 + 重建 channel 放大 RabbitMQ 压力；数据最终丢失风险
- 改进：重入队前检查 delivery 计数，超阈值投到 DLQ 或丢弃并告警

### 🔴 高：MQ 事件发布 fire-and-forget，无兜底

- 位置：[auth-service/internal/auth/service.go](file:///home/bhh/Desktop/k8s/k8s-demo/auth-service/internal/auth/service.go#L129-L134)
- 问题：登录成功后 `go s.publishLoginEvent(...)` 在 goroutine 里发布，失败只打日志
- 影响：审计日志是登录行为的可靠记录，MQ 短暂不可用时这条审计永远丢失，无补偿/重试
- 改进：本地消息表/Outbox 模式，先写 MySQL（与登录同事务），再异步投递

### 🟠 中：分布式限流"每实例独立"，多副本失效

- 位置：[gateway/internal/middleware/metrics.go](file:///home/bhh/Desktop/k8s/k8s-demo/gateway/internal/middleware/metrics.go)（IP 令牌桶为单进程内存实现）
- 问题：gateway 在 K8s 有 [2 副本 + HPA 可到 5](file:///home/bhh/Desktop/k8s/k8s-demo/deploy/k8s/gateway.yaml#L86-L105)，每个副本各限各的
- 影响：限流目标 100 QPS → 5 副本 = 实际放行 500 QPS，限流名不副实
- 对比：auth-service 的 Redis 滑动窗口限流才是真正的分布式限流（键在 Redis 共享）
- 改进：限流计数放进 Redis，或接受"单机限流"语义

### 🟠 中：熔断器状态不共享

- 位置：[gateway/internal/breaker/circuit.go](file:///home/bhh/Desktop/k8s/k8s-demo/gateway/internal/breaker/circuit.go#L40-L45)
- 问题：熔断状态是每个 gateway Pod 各一份
- 影响：5 副本时 auth-service 挂了，可能 1 个副本已熔断返回 503，其余 4 个还在把流量打向已死的服务
- 改进：生产上熔断状态应存 Redis/外部存储（或接受演示语义）

### 🟠 中：审计链路"至少一次"语义，可能重复写

- 位置：[audit-service/internal/mq/consumer.go](file:///home/bhh/Desktop/k8s/k8s-demo/audit-service/internal/mq/consumer.go#L120-L166)（Ack 前写库）
- 问题：写库成功但 Ack 消息丢失 → 重新投递 → 重复写入审计日志
- 改进：审计表加唯一键（如 username+traceID+时间）或消费端去重

### 🟢 低：网关 JWT 校验后未把用户身份传给下游

- 位置：[gateway/internal/proxy/handler.go](file:///home/bhh/Desktop/k8s/k8s-demo/gateway/internal/proxy/handler.go#L51)
- 问题：网关校验 JWT 后，下游服务需要身份信息时得自己再解一次 JWT，校验逻辑重复
- 改进：网关解出 claims 后注入 `X-User-ID` header 再转发

### 🟢 低：Secret 明文入库

- 位置：[deploy/k8s/secret.yaml](file:///home/bhh/Desktop/k8s/k8s-demo/deploy/k8s/secret.yaml)
- 问题：密码为 base64 明文
- 改进：生产接 Vault / SealedSecrets

## 二、演示取舍（刻意为之，但要知道边界）

| 设计 | 问题 | 为什么可接受 |
| --- | --- | --- |
| 单机 compose 部署 | 无高可用、共享存储 | 用于演示开发 |
| Consul 10s 缓存+轮询 | 感知实例变化有延迟 | 故意演示"缓存+降级" |
| 业务调用走 HTTP | 非 RPC（Kitex/gRPC） | 降低门槛，聚焦稳定性概念 |
| 网关自研实现 | 能力简陋（无灰度/协议转换） | 演示"网关长什么样" |
| 每个组件独立 git | 版本同步靠手动 | 已合并为单仓库 |

## 三、架构层面缺什么（对演示项目不算错，但要知道）

1. **无认证/授权边界**：JWT 只有网关侧，服务间调用无互信（内网裸调）。生产会加 mTLS 或 Mesh。
2. **无弹性退避**：auth-service 登录对 MySQL 是同步直连，MySQL 抖动直接变 5xx；熔断保护的是"网关→auth"，不是"auth→MySQL"。
3. **HPA 基于 CPU 单指标**：对 IO 密集型服务（MySQL 查询、MQ 消费）CPU 不敏感，应加自定义指标（QPS、队列深度）。
4. **单 region 单集群**：无多活/容灾设计（演示项目合理）。
5. **Secret 明文**：见上，生产应接 Vault / SealedSecrets。

## 总结（按优先级）

| 优先级 | 问题 | 影响 |
| --- | --- | --- |
| 🔴 高 | 审计消息无重试上限、无 DLQ | 数据最终丢失风险 |
| 🔴 高 | MQ 发布 fire-and-forget 无兜底 | 审计缺失 |
| 🟠 中 | 限流/熔断多副本失效 | 稳定性能力"打折" |
| 🟠 中 | 审计重复写入 | 数据脏 |
| 🟢 低 | 网关身份不传递、Secret 明文 | 安全/设计完善度 |

## 核心结论

作为**概念演示**本项目非常成功（每个稳定性概念都有真实实现）；但若要"仿照生产"，
最该补的是**消息可靠投递（Outbox/DLQ）** 和 **共享状态（限流/熔断去中心化）** 这两块。
