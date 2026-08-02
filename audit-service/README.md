# k8s-demo Audit Service

审计事件消费服务（Go 实现），演示分布式主流程中的"消息队列异步解耦"环节：

- **消息消费**：消费 RabbitMQ topic 交换机 `user.events` 队列 `audit.user.login`（路由键 `user.login`），prefetch=1
- **落库**：将登录事件写入 MySQL `audit_logs` 表（自动建表）
- **跨 MQ 链路追踪**：从消息 header 解析 W3C `traceparent`（auth-service 发布时注入），恢复远端父 Span 并创建消费子 Span `user.login.consume`，实现"登录 → MQ → 消费"全链路 Trace
- **消费可靠性**：解析失败 Nack 丢弃（毒消息），持久化失败 Nack 重新入队并重建 channel；channel 异常自动重连（指数退避）
- **服务发现**：注册到 Consul
- **查询 API**：`GET /api/v1/audit/logs?limit=50`（前端 Dashboard 使用）
- **监控**：Prometheus 指标（消费量、消费错误、处理延迟、落库结果）

## 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| APP_PORT | 8082 | 监听端口 |
| MYSQL_DSN | root:root@tcp(localhost:3306)/k8s_demo?... | MySQL 连接串 |
| RABBITMQ_URL | amqp://guest:guest@localhost:5672/ | RabbitMQ 连接串 |
| CONSUL_ADDR | localhost:8500 | Consul 地址 |
| HOST_IP | (自动探测) | 注册到 Consul 的实例 IP |
| OTEL_EXPORTER_OTLP_ENDPOINT | localhost:4317 | OTLP gRPC collector |
| LOG_LEVEL | info | 日志级别 |

## 数据模型

- `audit_logs`：id, username, event, trace_id, source_ip, user_agent, created_at
