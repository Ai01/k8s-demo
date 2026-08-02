import axios, { AxiosError } from "axios";

/**
 * 全局 API 客户端
 * baseURL 为 "/api/v1"，本地开发由 Vite 代理转发到后端，生产环境由 Nginx 转发。
 */
const client = axios.create({
  baseURL: "/api/v1",
  timeout: 15000,
});

// 请求拦截器：存在 token 时自动携带 Authorization 头
client.interceptors.request.use((config) => {
  const token = localStorage.getItem("token");
  if (token) {
    config.headers.Authorization = `Bearer ${token}`;
  }
  return config;
});

interface ApiErrorBody {
  code?: string;
  message?: string;
}

// 响应拦截器：
// - 401 表示未认证/凭证失效，清除本地凭证并跳转登录页
// - 其余错误统一提取后端 message（缺失时回退到 code），以 Error 形式抛出
client.interceptors.response.use(
  (response) => response,
  (error: AxiosError<ApiErrorBody>) => {
    const status = error.response?.status;
    const data = error.response?.data;

    if (status === 401) {
      localStorage.removeItem("token");
      localStorage.removeItem("username");
      // 已在登录页时不做整页跳转，避免刷新丢失用户输入
      if (window.location.pathname !== "/login") {
        window.location.href = "/login";
      }
    }

    const message = data?.message || data?.code || "请求失败，请稍后再试";
    const err = new Error(message) as Error & { code?: string };
    if (data?.code) {
      err.code = data.code;
    }
    return Promise.reject(err);
  }
);

export default client;
