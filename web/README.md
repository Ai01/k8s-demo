# K8s 演示平台 - Web 前端

基于 **React 18 + Vite 5 + TypeScript 5** 的控制台前端，包含登录、注册与审计日志展示（Dashboard），界面文案为中文，无第三方 UI 组件库，样式为原生 CSS。

## 功能

- `/login` 登录：成功后在 `localStorage` 保存 `token` / `username`，并展示本次请求的 Trace ID
- `/register` 注册：本地校验（用户名 ≥ 3 字符、密码 ≥ 6 位、两次密码一致），注册成功后跳转登录页
- `/dashboard` 受保护页面：展示欢迎语与最近 50 条审计日志，支持刷新与退出登录
- 未登录访问 `/dashboard` 自动跳转 `/login`；根路径按登录态跳转

## 本地开发

```bash
npm install
npm run dev      # 启动 Vite，默认 http://localhost:5173
npm run build    # 类型检查 + 产物构建到 dist/
npm run preview  # 预览构建产物
```

### 接口代理

开发环境由 Vite 代理转发：

```ts
server.proxy = {
  "/api": {
    target: "http://localhost:8080", // 后端地址，按需修改
    changeOrigin: true,
  },
};
```

## Docker 部署

多阶段构建，产物由 Nginx 托管：

```bash
docker build -t k8s-demo-web .
docker run -p 8081:80 k8s-demo-web
```

Nginx 将 `/api` 反向代理到 `http://gateway:8080`（K8s 集群内服务名，按实际环境调整），其余请求返回前端 SPA 页面（`try_files ... /index.html`，保证前端路由刷新可用）。

## 目录结构

```
web/
├── Dockerfile / nginx.conf    # 容器化构建与反向代理配置
├── vite.config.ts             # Vite 配置（端口 5173 + /api 代理）
├── src/
│   ├── api/client.ts          # axios 实例（请求/响应拦截器）
│   ├── pages/                 # Login / Register / Dashboard
│   ├── types.ts               # Token / User / AuditLog 类型
│   ├── App.tsx                # 路由配置
│   └── index.css              # 全局样式
```
