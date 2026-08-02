# k8s-demo Gateway

k8s-demo 项目的 API 网关（Go 实现），演示分布式系统的网关能力：

- **路由转发**：`/api/v1/*` 请求反向代理到下游服务（auth-service / audit-service）
- **服务发现**：通过 Consul HTTP API 解析下游实例，10s 缓存 + 轮询调度；Consul 不可用时自动降级到直连地址（容灾演示）
- **限流**：基于客户端 IP 的令牌桶限流（`golang.org/x/time/rate`），超限返回 429
- **熔断**：按上游服务的滑动窗口熔断（错误率 > 50% 且样本 >= 10 时打开，10s 冷却后半开探测）
- **全链路 Trace**：OpenTelemetry OTLP 上报到 Jaeger，W3C traceparent 自动透传下游
- **监控**：Prometheus 指标 `/metrics`（请求量、延迟、限流拒绝、熔断状态、上游失败）

## 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| APP_PORT | 8080 | 监听端口 |
| CONSUL_ADDR | localhost:8500 | Consul HTTP API 地址 |
| AUTH_SERVICE_DIRECT_ADDR | auth-service:8081 | auth-service 直连降级地址 |
| AUDIT_SERVICE_DIRECT_ADDR | audit-service:8082 | audit-service 直连降级地址 |
| RATE_LIMIT_QPS | 100 | 每 IP 限流 QPS |
| JWT_SECRET | change-me | 网关侧校验 JWT 的 HS256 密钥 |
| OTEL_EXPORTER_OTLP_ENDPOINT | localhost:4317 | OTLP gRPC collector 地址 |
| LOG_LEVEL | info | 日志级别 |

## 端点

- `POST /api/v1/auth/register`、`POST /api/v1/auth/login` → 转发 auth-service
- `GET /api/v1/user/me` → 网关侧校验 JWT 后转发 auth-service
- `GET /api/v1/audit/logs` → 转发 audit-service
- `GET /healthz` / `GET /readyz` / `GET /metrics`
