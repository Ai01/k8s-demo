import { useState } from "react";
import type { FormEvent } from "react";
import { Link, useNavigate } from "react-router-dom";
import client from "../api/client";
import type { User } from "../types";

export default function Register() {
  const navigate = useNavigate();

  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);

  function validate(): string {
    if (!username.trim()) return "请输入用户名";
    if (username.trim().length < 3) return "用户名至少 3 个字符";
    if (!password) return "请输入密码";
    if (password.length < 6) return "密码至少 6 位";
    if (confirm !== password) return "两次输入的密码不一致";
    return "";
  }

  async function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const message = validate();
    if (message) {
      setError(message);
      return;
    }
    setError("");
    setLoading(true);
    try {
      await client.post<User>("/auth/register", {
        username: username.trim(),
        password,
      });
      navigate("/login", { state: { registered: true }, replace: true });
    } catch (err) {
      const e = err as Error & { code?: string };
      if (e.code === "USER_EXISTS") {
        setError("用户名已存在");
      } else if (e.code === "BAD_REQUEST") {
        setError("请求参数不合法，请检查输入");
      } else {
        setError(e.message || "注册失败，请稍后再试");
      }
      setLoading(false);
    }
  }

  return (
    <div className="auth-page">
      <div className="auth-card">
        <div className="auth-brand">
          <span className="auth-logo">K8s</span>
          <h1 className="auth-title">创建账号</h1>
          <p className="auth-subtitle">注册后即可登录查看审计日志</p>
        </div>

        {error && <div className="alert alert-error">{error}</div>}

        <form className="auth-form" onSubmit={handleSubmit}>
          <div className="field">
            <label htmlFor="reg-username">用户名</label>
            <input
              id="reg-username"
              type="text"
              autoComplete="username"
              placeholder="至少 3 个字符"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
          </div>
          <div className="field">
            <label htmlFor="reg-password">密码</label>
            <input
              id="reg-password"
              type="password"
              autoComplete="new-password"
              placeholder="至少 6 位"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </div>
          <div className="field">
            <label htmlFor="reg-confirm">确认密码</label>
            <input
              id="reg-confirm"
              type="password"
              autoComplete="new-password"
              placeholder="再次输入密码"
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
            />
          </div>
          <button className="btn btn-primary btn-block" type="submit" disabled={loading}>
            {loading ? "注册中…" : "注 册"}
          </button>
        </form>

        <p className="auth-switch">
          已有账号？<Link to="/login">返回登录</Link>
        </p>
      </div>
    </div>
  );
}
