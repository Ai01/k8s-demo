# k8s-demo Auth Service

用户认证服务（Go 实现），演示分布式主流程中的"用户登录"环节：

- **注册/登录/当前用户**：`/api/v1/auth/register`、`/api/v1/auth/login`、`/api/v1/user/me`
- **MySQL**：用户表存储（启动时自动建表，空库时播种演示账号 `admin/admin123`，密码 bcrypt 加密）
- **Redis 缓存**：登录限流滑动窗口计数器 + JWT jti 令牌存储（1h TTL，用于校验 token 有效性）
- **消息队列**：登录成功后向 RabbitMQ topic 交换机 `user.events` 发布 `user.login` 事件（携带 W3C traceparent，实现跨 MQ 链路追踪；发布失败不影响登录响应，容灾降级）
- **服务发现**：注册到 Consul（HTTP 健康检查 `/healthz`）
- **限流**：双层限流 —— 全局内存令牌桶（50 rps）+ Redis 每 IP+用户名 60s 窗口限流（默认 10 次/分钟）
- **全链路 Trace**：OpenTelemetry OTLP 上报 Jaeger
- **监控**：Prometheus 指标 `/metrics`（登录成功/失败/限流次数、注册次数、DB 错误、MQ 发布）

## 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| APP_PORT | 8081 | 监听端口 |
| MYSQL_DSN | root:root@tcp(localhost:3306)/k8s_demo?... | MySQL 连接串 |
| REDIS_ADDR | localhost:6379 | Redis 地址 |
| RABBITMQ_URL | amqp://guest:guest@localhost:5672/ | RabbitMQ 连接串 |
| CONSUL_ADDR | localhost:8500 | Consul 地址 |
| HOST_IP | (自动探测) | 注册到 Consul 的实例 IP |
| JWT_SECRET | change-me | JWT HS256 密钥 |
| LOGIN_RATE_LIMIT | 10 | Redis 滑动窗口限流阈值（次/分钟） |
| OTEL_EXPORTER_OTLP_ENDPOINT | localhost:4317 | OTLP gRPC collector |
| LOG_LEVEL | info | 日志级别 |

## 数据模型

- `users`：id, username(唯一), password_hash, roles, created_at, updated_at
