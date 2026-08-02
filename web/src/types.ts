export interface Token {
  /** 登录成功后下发的 JWT */
  token: string;
  username: string;
  /** 登录请求对应的链路 Trace ID */
  traceId: string;
}

export interface User {
  id: number;
  username: string;
  roles: string[];
}

export interface AuditLog {
  id: number;
  username: string;
  event: string;
  traceId: string;
  sourceIp: string;
  createdAt: string;
}
