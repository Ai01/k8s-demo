.PHONY: help build up down ps logs restart status hosts k8s-apply k8s-delete

help: ## 显示帮助
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

build: ## 构建所有应用镜像（docker compose build）
	docker compose build

up: ## 启动全栈（构建 + 后台运行）
	docker compose up -d --build

down: ## 停止并移除容器（保留数据卷）
	docker compose down

ps: ## 查看容器状态
	docker compose ps

logs: ## 跟踪所有服务日志
	docker compose logs -f

restart-gateway: ## 重启网关（演示熔断/容灾时常用）
	docker compose restart gateway

restart-auth: ## 重启 auth-service
	docker compose restart auth-service

status: ## 各服务健康检查汇总
	@echo "== 服务健康状态 =="
	@for p in 8000 8080 8081 8082; do \
		if curl -sf http://localhost:$$p/healthz >/dev/null 2>&1; then \
			echo "  localhost:$$p  OK"; \
		else \
			echo "  localhost:$$p  DOWN"; \
		fi; \
	done

k8s-apply: ## 应用 k8s 清单（需要 kubectl + kustomize）
	kubectl apply -k k8s/

hosts: ## 配置 minikube 域名到 /etc/hosts（Ingress 一键映射，幂等）
	./setup-hosts.sh

k8s-delete: ## 删除 k8s 资源
	kubectl delete -k k8s/
