export type ConnectionCheck = {
  reachable: boolean;
  http_status: number;
  stage: string;
  duration_ms: number;
};

export function publicHTTPFailure(check: ConnectionCheck | undefined): number | undefined {
  if (check?.reachable && (check.http_status < 200 || check.http_status >= 300)) return check.http_status;
}

export const connectionLabels: Record<string, string> = {
  http_response: '已收到 HTTPS 响应',
  dns: '域名解析失败',
  tls: 'TLS 证书验证失败',
  connection: '网络连接失败',
  timeout: '连接超时',
  cancelled: '检查已取消',
  transport: '传输失败',
  request: '请求无效',
};
