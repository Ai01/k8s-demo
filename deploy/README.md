# k8s-demo Deploy

k8s-demo 项目的部署仓库：包含 **docker-compose 全栈编排** 与 **Kubernetes 清单**（kustomize）。

## 快速开始（Docker Compose）

前置条件：Docker Engine 24+ / Docker Compose v2。

```bash
# 1. 从仓库根目录进入本目录
cd deploy

# 2. 构建并启动全栈（首次会拉取基础镜像，需几分钟）
docker compose up -d --build

# 3. 查看状态
docker compose ps
```

全部就绪后访问：

| 入口 | 地址 | 说明 |
| --- | --- | --- |
| Web 前端 | http://localhost:8000 | 注册/登录/审计日志面板（演示账号 admin / admin123） |
| API 网关 | http://localhost:8080 | `/api/v1/*`、`/healthz`、`/metrics` |
| Jaeger | http://localhost:16686 | 全链路 Trace（登录 → 网关 → auth-service → MQ → audit-service） |
| Grafana | http://localhost:3000 | 账号 admin/admin，内置"服务监控"与"基础设施"看板 |
| Prometheus | http://localhost:9090 | 指标查询 + 告警规则 |
| Consul | http://localhost:8500 | 服务发现（能看到各服务注册与健康检查） |
| RabbitMQ | http://localhost:15672 | 账号 guest/guest，查看 user.events 交换机与队列积压 |

## 演示走查（核心稳定性功能）

1. **注册/登录**：打开 http://localhost:8000，注册新账号或用 admin/admin123 登录。
2. **全链路 Trace**：登录后记下页面展示的 Trace ID，打开 Jaeger → Search → 输入该 Trace ID，可看到
   `gateway`（网关 span）→ `auth-service`（登录 span）→ MQ 消费 span（`user.login.consume`，在 audit-service 下）
   的完整调用链。
3. **消息队列异步解耦**：登录成功后，audit-service 通过 RabbitMQ 消费 `user.login` 事件并写入 MySQL；
   Web Dashboard 的审计日志表格会实时出现一条记录。
4. **监控**：Grafana "服务监控"看板展示请求速率/延迟/错误率/限流拒绝/熔断状态/登录指标。
5. **限流**：快速连续点击登录（>10 次/分钟），会收到 429 RATE_LIMITED（Redis 滑动窗口限流）。
6. **熔断/容灾**：`docker compose stop auth-service` 后连续请求登录，网关熔断器打开（503 CIRCUIT_OPEN）；
   重启 auth-service 后熔断器自动恢复。
7. **服务发现**：`docker compose scale auth-service=2` 后再看 Consul，能看到两个实例；网关轮询负载均衡。

## Kubernetes 部署

前置条件：kubectl + kustomize（或 kubectl 1.14+ 内置），已部署 nginx-ingress-controller（minikube 可 `minikube addons enable ingress`）。

```bash
# 先在集群内构建并推送 4 个应用镜像（k8s-demo/gateway、auth-service、audit-service、web:latest），
# minikube 本地环境：docker build 后执行 minikube image load（同名镜像需递增 tag，如 web:v2）
# 或将 k8s 清单中的镜像替换为你自己的 registry 地址。

kubectl apply -k deploy/k8s/
```

### 域名访问（minikube 一键配置 hosts）

所有带 Web 界面的服务均通过 **Ingress + 域名** 访问。运行脚本自动获取 minikube 节点 IP 并写入 `/etc/hosts`（幂等，重复执行不会叠加，IP 变化后重跑即可）：

```bash
cd deploy
./setup-hosts.sh        # 自动获取 minikube IP，写入全部 Ingress 域名到 /etc/hosts
./setup-hosts.sh -n     # dry-run，仅预览将写入的内容
```

也可在 deploy 目录下执行 `make hosts` 完成同样操作。

之后直接用域名访问（无需 port-forward / NodePort）：

| 域名 | 后端服务 | 说明 |
| --- | --- | --- |
| http://k8s-demo.local | web (80) | Web 前端（注册/登录/审计面板，演示账号 admin/admin123） |
| http://k8s-demo.local/api | gateway (8080) | API 网关（`/api/v1/*`、`/healthz`、`/metrics`） |
| http://jaeger.k8s-demo.local | jaeger (16686) | 全链路 Trace |
| http://consul.k8s-demo.local | consul (8500) | 服务发现 UI |
| http://rabbitmq.k8s-demo.local | rabbitmq (15672) | 消息队列管理台（guest/guest） |
| http://prometheus.k8s-demo.local | prometheus (9090) | 指标查询与告警规则 |
| http://grafana.k8s-demo.local | grafana (3000) | 监控看板（admin/admin） |

> Prometheus / Grafana 的抓取配置、告警规则、数据源与看板由 `configMapGenerator` 打包为
> ConfigMap 自动注入（kustomize 限制无法引用上级目录，故使用 `k8s/monitoring/` 下的副本，
> 对应 `observability` 仓库文件保持同步，见 kustomization.yaml）。

> 注意：minikube（docker driver）重启后节点 IP 可能变化，重跑 `./setup-hosts.sh` 即可——脚本会先删除旧域名行再写入，不会残留过期 IP。

说明：

- 网关与 auth-service 各部署 2 副本并配置 **HPA**（CPU 60%，2~5 副本）；
- 所有应用配置了 liveness/readiness 探针与资源 requests/limits；
- Prometheus 注解 `prometheus.io/scrape` 已标注，便于 ServiceMonitor 抓取；
- 命名空间统一为 `k8s-demo`。

## 目录结构

```
deploy/
├── docker-compose.yml      # 全栈编排（基础组件 + 监控 + 4 个应用）
├── setup-hosts.sh          # minikube 域名一键写入 /etc/hosts（幂等，可用 make hosts）
├── init/                   # MySQL 初始化脚本
├── k8s/                    # kustomize 清单（namespace/statefulset/deployment/hpa/ingress/prometheus/grafana）
│   └── monitoring/         # Prometheus/Grafana 配置副本（K8s 用，与 observability 仓库同步）
└── Makefile                # 常用命令快捷入口（make up / make logs / ...）
```

监控配置（prometheus.yml、告警规则、Grafana 数据源与看板）在独立的 `observability` 仓库中：
- compose 环境通过相对路径 `../observability` 挂载；
- K8s 环境由 `k8s/monitoring/` 副本经 `configMapGenerator` 注入。
