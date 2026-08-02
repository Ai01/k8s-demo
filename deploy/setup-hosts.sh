#!/usr/bin/env bash
# k8s-demo 域名配置脚本（minikube 环境）
# 把 deploy 里所有通过 Ingress 暴露的服务域名写入 /etc/hosts，并做到幂等（重复执行不会叠加）。
#
# 用法：
#   ./setup-hosts.sh            # 自动获取 minikube IP 并写入 /etc/hosts
#   ./setup-hosts.sh -n         # dry-run：只打印将写入的内容，不修改
#
# 说明：mysql/redis/consul 等内部组件走集群内 Service 访问，无需 hosts 映射；
#       只有带 Web 界面、经 Ingress 暴露的服务才需要域名（见 deploy/k8s/ingress.yaml）。

set -euo pipefail

DRY_RUN=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    -n|--dry-run) DRY_RUN=1 ;;
    *) echo "未知参数: $1（仅支持 -n/--dry-run）" >&2; exit 1 ;;
  esac
  shift
done

HOSTS_FILE=${HOSTS_FILE:-/etc/hosts}

# 与 deploy/k8s/ingress.yaml 中的 host 保持一致
DOMAINS="k8s-demo.local jaeger.k8s-demo.local consul.k8s-demo.local rabbitmq.k8s-demo.local prometheus.k8s-demo.local grafana.k8s-demo.local"
MARK="k8s-demo\.local"  # 匹配所有以 k8s-demo.local 结尾的域名，用于幂等清理旧行

# 获取 minikube 节点 IP（docker driver 需在 docker 组内，非 docker 组直接 minikube ip）
MINIKUBE_IP=$(sg docker -c 'minikube ip' 2>/dev/null | tail -1)
if [ -z "${MINIKUBE_IP}" ]; then
  MINIKUBE_IP=$(minikube ip 2>/dev/null | tail -1)
fi

if [ -z "${MINIKUBE_IP}" ]; then
  echo "错误: 无法获取 minikube IP，请确认 minikube 已启动" >&2
  exit 1
fi

LINE="${MINIKUBE_IP} ${DOMAINS}"
echo "minikube IP: ${MINIKUBE_IP}"
echo "待写入: ${LINE}"

if [ "${DRY_RUN}" -eq 1 ]; then
  echo "(dry-run，未修改 ${HOSTS_FILE})"
  exit 0
fi

# 幂等更新：先删除旧的 k8s-demo 域名行，再追加
sudo sed -i "/${MARK}/d" "${HOSTS_FILE}"
echo "${LINE}" | sudo tee -a "${HOSTS_FILE}" >/dev/null

echo "已更新 ${HOSTS_FILE}，可通过以下域名访问："
for d in ${DOMAINS}; do
  printf "  http://%s\n" "$d"
done
