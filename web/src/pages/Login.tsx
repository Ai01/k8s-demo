import { useState } from "react";
import type { FormEvent } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import client from "../api/client";
import type { Token } from "../types";

interface LoginLocationState {
  registered?: boolean;
}

export default function Login() {
  const navigate = useNavigate();
  const location = useLocation();
  const state = (location.state ?? {}) as LoginLocationState;

  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [traceId, setTraceId] = useState("");
  const [loading, setLoading] = useState(false);

  async function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!username.trim() || !password) {
      setError("请输入用户名和密码");
      return;
    }
    setError("");
    setTraceId("");
    setLoading(true);
    try {
      const res = await client.post<Token>("/auth/login", {
        username: username.trim(),
        password,
      });
      const { token, username: uname, traceId: tid } = res.data;
      localStorage.setItem("token", token);
      localStorage.setItem("username", uname);
      setTraceId(tid);
      // 短暂停留展示 Trace ID 后进入控制台
      window.setTimeout(() => navigate("/dashboard", { replace: true }), 900);
    } catch (err) {
      const e = err as Error & { code?: string };
      if (e.code === "BAD_CREDENTIALS") {
        setError("用户名或密码错误");
      } else if (e.code === "RATE_LIMITED") {
        setError("登录过于频繁，请稍后再试");
      } else {
        setError(e.message || "登录失败，请稍后再试");
      }
      setLoading(false);
    }
  }

  return (
    <div className="auth-page">
      <div className="auth-card">
        <div className="auth-brand">
          <span className="auth-logo">K8s</span>
          <h1 className="auth-title">K8s 演示平台</h1>
          <p className="auth-subtitle">登录后查看审计日志</p>
        </div>

        {state.registered && <div className="alert alert-success">注册成功，请登录</div>}
        {error && <div className="alert alert-error">{error}</div>}
        {traceId && <div className="alert alert-success">本次请求 Trace ID: {traceId}</div>}

        <form className="auth-form" onSubmit={handleSubmit}>
          <div className="field">
            <label htmlFor="login-username">用户名</label>
            <input
              id="login-username"
              type="text"
              autoComplete="username"
              placeholder="请输入用户名"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
          </div>
          <div className="field">
            <label htmlFor="login-password">密码</label>
            <input
              id="login-password"
              type="password"
              autoComplete="current-password"
              placeholder="请输入密码"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </div>
          <button className="btn btn-primary btn-block" type="submit" disabled={loading}>
            {loading ? "登录中…" : "登 录"}
          </button>
        </form>

        <p className="auth-switch">
          还没有账号？<Link to="/register">立即注册</Link>
        </p>
      </div>
    </div>
  );
}
