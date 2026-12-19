---
title: "Olivares AI 向けに HSTS・OCSP ステープリング・mTLS クライアント証明書でリバースプロキシ TLS を強化する"
description: >-
  セルフホスト版 Olivares AI の前段にある NGINX、Envoy、または HAProxy で厳格な
  TLS 1.3、HSTS、OCSP ステープリング、企業 PKI による mTLS クライアント証明書認証を
  有効化し、WebSocket・SSE・OIDC（Olivares AI Business） コールバックを維持する方法を解説します。
---

セルフホスト版 **Olivares AI** はデフォルトでポート `8443` の TLS を有効にして
います。企業環境では前段のポート `443` にハードニング済みリバースプロキシ
（**NGINX**、**Envoy**、または **HAProxy**）を配置するのが一般的です。
本ガイドでは、WebSocket ターミナル、Server-Sent Events（SSE）、パスキー、
および OIDC（Olivares AI Business） シングルサインオンを正常に維持したまま、厳格な TLS 1.3、
HTTP Strict Transport Security（HSTS）、OCSP ステープリング、企業 PKI ベースの
相互 TLS（mTLS）クライアント証明書検証をプロキシ層に導入する手順を示します。

:::note[トランスポート層の分離]
リバースプロキシの mTLS は、トラフィックが Olivares AI に到達する前に境界で
ブラウザと API クライアントを認証します。Olivares AI 本体の `127.0.0.1:8443`
のループバック TLS は有効のままにし、アップストリーム接続を Olivares AI の CA
証明書で検証してください。Olivares AI Business のリモートエッジコレクタには、
引き続き専用の gRPC リスナー（`8444`）と `--grpc-client-ca` を使用します。
未文書化の Olivares AI フラグは不要です。
:::

## 1. リバースプロキシ背後の Olivares AI を準備する

`/etc/olivares/olivares.env` でエンジンをループバックのみにバインドし、正規の
公開オリジンと信頼済みプロキシ CIDR を指定します。

```ini
OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"
OLIVARES_PUBLIC_URL="https://olivares.example.com"
OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"
```

プロキシがアップストリーム TLS 接続を検証できるよう、Olivares AI のローカル CA
証明書をエクスポートします（`proxy_ssl_verify on`）。

```bash
curl -k https://127.0.0.1:8443/v1/server/ca.crt -o /etc/nginx/tls/olivares-ca.crt
openssl x509 -in /etc/nginx/tls/olivares-ca.crt -noout -fingerprint -sha256
```

プロキシを有効化する前に、SHA-256 フィンガープリントをサーバーの `/trust`
ページと照合してください。

## 制御マトリクス

| 制御項目 | プロキシ設定 | Olivares AI への運用影響 |
|---|---|---|
| 厳格な TLS 1.3 | `TLSv1.3` のみ（必要時のみ AEAD 限定 TLS 1.2） | モダンブラウザや CLI を阻害せず脆弱な CBC/RSA 鍵交換を排除 |
| HSTS | `Strict-Transport-Security: max-age=63072000; includeSubDomains` | ダウングレード攻撃を防止。内部専用ドメインでは `preload` を省略 |
| OCSP ステープリング | `ssl_stapling on` + 検証済み発行者チェーン + DNS リゾルバ | ハンドシェイク遅延を削減し、制限ネットワークでの直接 OCSP 照会を回避 |
| クライアント mTLS | `ssl_client_certificate` + CRL + `ssl_verify_client` | `/v1/*` やコンソール到達前に未認証端末を遮断 |
| ストリーミング維持 | HTTP/1.1 アップストリーム、`Upgrade`/`Connection`、バッファ無効、`1h` タイムアウト | ライブターミナル（WebSocket）とイベントストリーム（SSE）の切断を防止 |

## 2. 選択肢 A: ハードニング済み NGINX 構成

検証済みの `deploy/reverse-proxy/nginx.conf` に TLS 1.3、OCSP ステープリング、
HSTS、および企業 PKI mTLS を追加します。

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

    # 厳格な TLS 1.3 ハードニング
    ssl_protocols TLSv1.3;
    ssl_prefer_server_ciphers off;
    ssl_session_timeout 10m;
    ssl_session_cache shared:OLIVARES_TLS:10m;
    ssl_session_tickets off;

    # OCSP ステープリング
    ssl_stapling on;
    ssl_stapling_verify on;
    ssl_trusted_certificate /etc/nginx/tls/issuer-chain.pem;
    resolver 10.200.0.53 valid=300s;
    resolver_timeout 5s;

    # 企業 PKI 相互 TLS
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

:::tip[`ssl_verify_client optional` と明示的 `403` チェックの併用]
`ssl_verify_client on` は TLS ハンドシェイク段階で接続を拒否します。
`optional` と `if ($ssl_client_verify != SUCCESS) { return 403; }` を併用
すると、ロードバランサーのヘルスチェック等に限定的な例外を設けつつ、その他
すべての未認証リクエストを Olivares AI 到達前に拒否できます。
:::

## 3. 選択肢 B: ハードニング済み Envoy Proxy 構成

**Envoy** では `DownstreamTlsContext` で TLS 1.3、クライアント証明書検証、
事前取得済み OCSP ステープル（`ocsp_staple`）を指定します。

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

あわせて `upgrade_configs: [{ upgrade_type: websocket }]`、ストリーミングルート
への `timeout: 0s`、`response_headers_to_add` への HSTS ヘッダー、および
`127.0.0.1:8443` 向けの `UpstreamTlsContext`（`sni: olivares.example.com`、
`trusted_ca: /etc/envoy/tls/olivares-ca.crt`）を設定します。

## 4. 選択肢 C: ハードニング済み HAProxy 構成

**HAProxy** では `ssl-min-ver TLSv1.3`、クライアント CA/CRL 検証、OCSP
ステープリング（`.pem.ocsp` ファイル経由）、および `timeout tunnel 1h` を
組み合わせます。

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

## 5. WebSocket・SSE・OIDC コールバックの維持（OIDC は Olivares AI Business）

- **WebSocket ターミナル:** アップストリーム間で `proxy_http_version 1.1`、
  `Upgrade`、`Connection` ヘッダーを維持します。
- **SSE イベントストリーム:** レスポンスバッファリングを無効化し
  （`proxy_buffering off`）、読み取り／トンネルタイムアウトを `1h` 以上に設定
  します。
- **OIDC（Olivares AI Business） ブラウザコールバック:** 標準的なブラウザベース OIDC リダイレクトは
  ユーザーのブラウザ経由で `https://olivares.example.com/...` へ戻るため、
  クライアント証明書が自動提示されます。`X-Forwarded-Host` と
  `X-Forwarded-Proto` が `OLIVARES_PUBLIC_URL` と厳密に一致することを確認して
  ください。
- **OCSP 非対応のプライベート PKI:** 内部 CA が OCSP レスポンダを持たない
  場合は `ssl_stapling` を無効にし、短期証明書と CRL 自動更新で運用します。

## 検証チェックリスト

```bash
# 1. TLS 1.3、OCSP ステープリング応答、mTLS ハンドシェイクを確認
openssl s_client -connect olivares.example.com:443 \
  -servername olivares.example.com -tls1_3 -status \
  -cert /path/to/operator-client.crt -key /path/to/operator-client.key </dev/null

# 2. 有効なクライアント証明書で HSTS ヘッダーを確認
curl -fsSI --cert /path/to/operator-client.crt --key /path/to/operator-client.key \
  https://olivares.example.com/ | grep -i strict-transport-security

# 3. 異常系テスト: クライアント証明書なしのアクセスが拒否されること（403 または TLS アラート）
curl -skI https://olivares.example.com/

# 4. Olivares AI 本体の稼働確認
olivares readyz
```

## トラブルシューティング

| 症状 | 主な原因 | 対処方法 |
|---|---|---|
| 正規ユーザーでも `403 Forbidden` または TLS アラート | `enterprise-client-ca.pem` の中間 CA 不足、CRL 期限切れ、または `ssl_verify_depth` 不足 | ルート＋発行 CA を結合し、CRL を更新して `ssl_verify_depth` を `2` 以上にします。 |
| `OCSP response: no response sent` | `ssl_trusted_certificate` 未設定、OCSP 通信遮断、または初回キャッシュ未生成 | 完全な発行者チェーンとリゾルバ到達性を確認し、`openssl` 検証を再度実行します。 |
| OIDC（Olivares AI Business） コールバックでリダイレクト URI 不一致 | `OLIVARES_LOGIN_TRUSTED_PROXIES` 未設定または `X-Forwarded-Proto` が `https` でない | `OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"` を設定し、ヘッダーと `OLIVARES_PUBLIC_URL` を照合します。 |
| ライブターミナルが 60 秒で切断される | プロキシの読み取りまたはトンネルタイムアウトが短い | `proxy_read_timeout`（NGINX）や `timeout tunnel`（HAProxy）を `1h` に設定します（Envoy は `timeout: 0s`）。 |
| SSE 更新が遅延または停止する | プロキシまたは WAF のバッファリングが有効 | NGINX で `proxy_buffering off;` とし、`text/event-stream` のバッファリングを無効にします。 |
| アップストリーム HTTPS で `502 Bad Gateway` | プロキシが Olivares AI CA を信頼していない、または SNI 不一致 | `/v1/server/ca.crt` を再取得して `/trust` と照合し、`proxy_ssl_name` を一致させます。 |

## 関連ドキュメント

- [ポートと証明書の変更](/ja/how-to/change-port-and-certificate/)
- [デプロイのハードニング](/ja/how-to/security-hardening/)
- SSO と SCIM アイデンティティ（Olivares AI Business）
- [Olivares AI と IdP の連携位置](/ja/explanation/architecture/where-it-fits-with-your-idp/)
- [セキュリティモデル](/ja/explanation/security/security-model/)
