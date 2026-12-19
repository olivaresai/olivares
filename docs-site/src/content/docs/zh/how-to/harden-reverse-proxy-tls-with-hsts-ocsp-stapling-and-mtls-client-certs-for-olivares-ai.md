---
title: "使用 HSTS、OCSP 装订与 mTLS 客户端证书加固 Olivares AI 的反向代理 TLS"
description: >-
  在自托管 Olivares AI 前端的 NGINX、Envoy 或 HAProxy 上启用严格 TLS 1.3、HSTS、
  OCSP 装订与企业 PKI 双向 TLS (mTLS) 客户端证书认证，同时保持 WebSocket、SSE 与
  OIDC（Olivares AI Business） 回调流正常运行。
---

自托管 **Olivares AI** 默认在 `8443` 端口启用 TLS，企业团队通常会在其前端的 `443`
端口部署加固后的反向代理（**NGINX**、**Envoy** 或 **HAProxy**）。本指南在代理层叠加
严格 TLS 1.3、HTTP 严格传输安全（HSTS）、OCSP 装订和基于企业 PKI 的双向 TLS（mTLS）
客户端证书校验，同时确保 WebSocket 终端、Server-Sent Events（SSE）、通行密钥和 OIDC（Olivares AI Business）
单点登录不受影响。

:::note[传输层职责边界]
反向代理 mTLS 在边界处对浏览器和 API 客户端完成认证，再将请求转发至 Olivares AI。
请保持 Olivares AI 在 `127.0.0.1:8443` 上的本机 TLS 开启，并使用 Olivares AI 的 CA
证书验证上游连接。Olivares AI Business 的远程边缘采集器请继续使用专用 gRPC 端口
（`8444`）与 `--grpc-client-ca`。无需任何未文档化的 Olivares AI 参数。
:::

## 1. 为反向代理准备 Olivares AI

在 `/etc/olivares/olivares.env` 中将引擎限制为仅监听回环地址，配置规范的对外 URL，并仅
信任来自本机代理的转发头：

```ini
OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"
OLIVARES_PUBLIC_URL="https://olivares.example.com"
OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"
```

导出 Olivares AI 本地 CA 证书，使反向代理能够校验上游 TLS 连接（`proxy_ssl_verify on`）：

```bash
curl -k https://127.0.0.1:8443/v1/server/ca.crt -o /etc/nginx/tls/olivares-ca.crt
openssl x509 -in /etc/nginx/tls/olivares-ca.crt -noout -fingerprint -sha256
```

启用代理前，请将该 SHA-256 指纹与服务器 `/trust` 页面显示的指纹逐字核对。

## 控制项矩阵

| 控制项 | 代理配置 | 对 Olivares AI 的运行影响 |
|---|---|---|
| 严格 TLS 1.3 | 仅 `TLSv1.3`（必要时可回退至 AEAD-only TLS 1.2） | 淘汰弱 CBC/RSA 套件，不影响现代浏览器与 CLI |
| HSTS | `Strict-Transport-Security: max-age=63072000; includeSubDomains` | 防止降级攻击；内部私有域名请勿添加 `preload` |
| OCSP 装订 | `ssl_stapling on` + 完整签发链 + DNS 解析器 | 降低握手延迟，避免受限网络内客户端直连 OCSP |
| 客户端 mTLS | `ssl_client_certificate` + CRL + `ssl_verify_client` | 在到达 `/v1/*` 与控制台之前拦截未授权设备 |
| 流式传输保护 | 上游 HTTP/1.1、`Upgrade`/`Connection`、关闭缓冲、`1h` 超时 | 防止实时终端（WebSocket）与事件流（SSE）中断 |

## 2. 方案 A：加固后的 NGINX 配置

在经验证的 `deploy/reverse-proxy/nginx.conf` 基础上叠加 TLS 1.3、OCSP 装订、HSTS 与
企业 PKI mTLS：

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 443 ssl http2;
    listen [::]:443 ssl http2;
    server_name olivares.example.com;

    ssl_certificate     /etc/nginx/tls/olivares.example.com.fullchain.pem;
    ssl_certificate_key /etc/nginx/tls/olivares.example.com.key.pem;

    # 严格 TLS 1.3 传输加固
    ssl_protocols TLSv1.3;
    ssl_prefer_server_ciphers off;
    ssl_session_timeout 10m;
    ssl_session_cache shared:OLIVARES_TLS:10m;
    ssl_session_tickets off;

    # OCSP 装订
    ssl_stapling on;
    ssl_stapling_verify on;
    ssl_trusted_certificate /etc/nginx/tls/issuer-chain.pem;
    resolver 10.200.0.53 valid=300s;
    resolver_timeout 5s;

    # 企业 PKI 双向 TLS
    ssl_client_certificate /etc/nginx/tls/enterprise-client-ca.pem;
    ssl_crl                /etc/nginx/tls/enterprise-client-ca.crl;
    ssl_verify_client      optional;
    ssl_verify_depth       2;

    add_header Strict-Transport-Security "max-age=63072000; includeSubDomains" always;
    add_header X-Content-Type-Options "nosniff" always;

    client_max_body_size 64m;

    location / {
        if ($ssl_client_verify != SUCCESS) {
            return 403;
        }

        proxy_pass https://127.0.0.1:8443;
        proxy_ssl_verify on;
        proxy_ssl_trusted_certificate /etc/nginx/tls/olivares-ca.crt;
        proxy_ssl_name olivares.example.com;
        proxy_ssl_server_name on;

        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_buffering off;
        proxy_read_timeout 1h;
    }
}
```

:::tip[为何采用 `ssl_verify_client optional` 搭配显式 `403` 检查？]
`ssl_verify_client on` 会在 TLS 握手阶段直接拒绝连接。采用 `optional` 搭配
`if ($ssl_client_verify != SUCCESS) { return 403; }` 可在需要时为负载均衡健康探针留出
极小范围的 location，同时在到达 Olivares AI 前拦截其余一切未认证流量。
:::

## 3. 方案 B：加固后的 Envoy Proxy 配置

在 **Envoy** 中通过 `DownstreamTlsContext` 强制 TLS 1.3、客户端证书校验与预取的
OCSP 装订（`ocsp_staple`）：

```yaml
transport_socket:
  name: envoy.transport_sockets.tls
  typed_config:
    "@type": type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext
    require_client_certificate: true
    common_tls_context:
      tls_params:
        tls_minimum_protocol_version: TLSv1_3
      tls_certificates:
        - certificate_chain:
            filename: /etc/envoy/tls/olivares.example.com.fullchain.pem
          private_key:
            filename: /etc/envoy/tls/olivares.example.com.key.pem
          ocsp_staple:
            filename: /etc/envoy/tls/olivares.example.com.ocsp.der
      validation_context:
        trusted_ca:
          filename: /etc/envoy/tls/enterprise-client-ca.pem
        crl:
          filename: /etc/envoy/tls/enterprise-client-ca.crl
```

同时配置 `upgrade_configs: [{ upgrade_type: websocket }]`、流式路由的 `timeout: 0s`、
`response_headers_to_add` 中的 HSTS 响应头，以及指向 `127.0.0.1:8443` 的
`UpstreamTlsContext`（`sni: olivares.example.com`、`trusted_ca: /etc/envoy/tls/olivares-ca.crt`）。

## 4. 方案 C：加固后的 HAProxy 配置

在 **HAProxy** 中组合 `ssl-min-ver TLSv1.3`、客户端 CA/CRL 校验、OCSP 装订（借助
`.pem.ocsp` 伴随文件）以及 `timeout tunnel 1h`：

```haproxy
frontend olivares_https
    bind *:443 ssl crt /etc/haproxy/tls/olivares.example.com.pem ssl-min-ver TLSv1.3 ca-file /etc/haproxy/tls/enterprise-client-ca.pem crl-file /etc/haproxy/tls/enterprise-client-ca.crl verify required alpn h2,http/1.1
    http-response set-header Strict-Transport-Security "max-age=63072000; includeSubDomains"
    http-request set-header X-Forwarded-Host %[req.hdr(Host)]
    http-request set-header X-Forwarded-Proto https
    default_backend olivares_core

backend olivares_core
    option forwardfor
    timeout tunnel 1h
    timeout server 1h
    server core1 127.0.0.1:8443 ssl verify required ca-file /etc/haproxy/tls/olivares-ca.crt sni str(olivares.example.com)
```

## 5. 保持 WebSocket、SSE 与 OIDC 回调正常（OIDC 为 Olivares AI Business）

- **WebSocket 终端：** 在上游连接保留 `proxy_http_version 1.1`、`Upgrade` 和 `Connection` 头。
- **SSE 事件流：** 关闭响应缓冲（`proxy_buffering off`），并将读取/隧道超时设为至少 `1h`。
- **OIDC（Olivares AI Business） 浏览器回调：** 标准浏览器 OIDC 重定向会从用户浏览器返回
  `https://olivares.example.com/...` 并自动出示企业客户端证书。请确认 `X-Forwarded-Host` 与
  `X-Forwarded-Proto` 与 `OLIVARES_PUBLIC_URL` 完全一致。
- **无 OCSP 的私有 PKI：** 若内部 CA 未部署 OCSP 响应器，请关闭 `ssl_stapling`，改用短周期
  证书加自动 CRL 轮换。

## 验证清单

```bash
# 1. 验证 TLS 1.3、OCSP 装订响应与 mTLS 握手
openssl s_client -connect olivares.example.com:443 \
  -servername olivares.example.com -tls1_3 -status \
  -cert /path/to/operator-client.crt -key /path/to/operator-client.key </dev/null

# 2. 使用有效客户端证书验证 HSTS 响应头
curl -fsSI --cert /path/to/operator-client.crt --key /path/to/operator-client.key \
  https://olivares.example.com/ | grep -i strict-transport-security

# 3. 反向测试：无客户端证书请求必须被拒绝（403 或 TLS 告警）
curl -skI https://olivares.example.com/

# 4. 验证 Olivares AI 本地就绪状态
olivares readyz
```

## 故障排查

| 现象 | 常见原因 | 处理方式 |
|---|---|---|
| 有效用户仍遇 `403 Forbidden` 或 TLS 告警 | `enterprise-client-ca.pem` 缺少中间 CA、CRL 过期或 `ssl_verify_depth` 过低 | 将根 CA 与签发 CA 合并至 `enterprise-client-ca.pem`，刷新 CRL 并提高 `ssl_verify_depth`。 |
| `OCSP response: no response sent` | 缺少 `ssl_trusted_certificate`、出站 OCSP 被拦截或首次缓存未命中 | 配置完整签发链、确认解析器可达并重新执行一次 `openssl` 探测。 |
| OIDC（Olivares AI Business） 回调报重定向 URI 不匹配 | 未设置 `OLIVARES_LOGIN_TRUSTED_PROXIES` 或 `X-Forwarded-Proto` 非 `https` | 设置 `OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"` 并核对转发头与 `OLIVARES_PUBLIC_URL`。 |
| 实时终端 60 秒后断开 | 代理读取或隧道超时过短 | 将 NGINX `proxy_read_timeout` 或 HAProxy `timeout tunnel` 提高至 `1h`（Envoy 为 `timeout: 0s`）。 |
| SSE 推送卡顿或成批到达 | 代理或 WAF 开启了响应缓冲 | 在 NGINX 中设置 `proxy_buffering off;` 并关闭 WAF 对 `text/event-stream` 的缓冲。 |
| 上游 HTTPS 返回 `502 Bad Gateway` | 代理不信任 Olivares AI CA 或 SNI 不匹配 | 重新导出 `/v1/server/ca.crt`，核对 `/trust` 指纹并使 `proxy_ssl_name` 与域名一致。 |

## 相关文档

- [更改端口和证书](/zh/how-to/change-port-and-certificate/)
- [加固部署](/zh/how-to/security-hardening/)
- SSO 与 SCIM 身份（Olivares AI Business）
- [Olivares AI 与 IdP 的协作定位](/zh/explanation/architecture/where-it-fits-with-your-idp/)
- [安全模型](/zh/explanation/security/security-model/)
