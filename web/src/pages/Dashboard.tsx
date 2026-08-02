import { useCallback, useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import client from "../api/client";
import type { AuditLog } from "../types";

interface AuditLogsResponse {
  items: AuditLog[];
}

/** 将 ISO 时间格式化为本地 "YYYY-MM-DD HH:mm:ss"，解析失败时原样返回 */
function formatTime(value: string): string {
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return value;
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(
    d.getHours()
  )}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export default function Dashboard() {
  const navigate = useNavigate();
  const username = localStorage.getItem("username") ?? "用户";

  const [logs, setLogs] = useState<AuditLog[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const fetchLogs = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const res = await client.get<AuditLogsResponse>("/audit/logs", {
        params: { limit: 50 },
      });
      setLogs(res.data.items ?? []);
    } catch (err) {
      setError((err as Error).message || "加载审计日志失败，请稍后再试");
    } finally {
      setLoading(false);
    }
  }, []);

  // 挂载时自动拉取（登录成功进入本页即触发）
  useEffect(() => {
    void fetchLogs();
  }, [fetchLogs]);

  function handleLogout() {
    localStorage.removeItem("token");
    localStorage.removeItem("username");
    navigate("/login", { replace: true });
  }

  return (
    <div className="dashboard">
      <header className="topbar">
        <div className="topbar-brand">
          <span className="topbar-logo">K8s</span>
          <span className="topbar-title">K8s 演示平台</span>
        </div>
        <div className="topbar-user">
          <span className="topbar-username" title="当前登录用户">
            你好，{username}
          </span>
          <button className="btn btn-ghost" onClick={handleLogout}>
            退出登录
          </button>
        </div>
      </header>

      <main className="dashboard-main">
        <div className="dashboard-head">
          <div>
            <h2 className="dashboard-title">审计日志</h2>
            <p className="dashboard-desc">最近 50 条操作记录</p>
          </div>
          <button
            className="btn btn-secondary"
            onClick={() => void fetchLogs()}
            disabled={loading}
          >
            {loading ? "刷新中…" : "刷新"}
          </button>
        </div>

        {error && <div className="alert alert-error">{error}</div>}

        <div className="table-card">
          {loading ? (
            <div className="state-box">正在加载审计日志…</div>
          ) : logs.length === 0 ? (
            <div className="state-box">暂无审计日志</div>
          ) : (
            <div className="table-wrap">
              <table className="log-table">
                <thead>
                  <tr>
                    <th>ID</th>
                    <th>用户</th>
                    <th>事件</th>
                    <th>Trace ID</th>
                    <th>来源 IP</th>
                    <th>时间</th>
                  </tr>
                </thead>
                <tbody>
                  {logs.map((log) => (
                    <tr key={log.id}>
                      <td>{log.id}</td>
                      <td>{log.username}</td>
                      <td>{log.event}</td>
                      <td className="mono">{log.traceId}</td>
                      <td>{log.sourceIp}</td>
                      <td>{formatTime(log.createdAt)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </main>
    </div>
  );
}
