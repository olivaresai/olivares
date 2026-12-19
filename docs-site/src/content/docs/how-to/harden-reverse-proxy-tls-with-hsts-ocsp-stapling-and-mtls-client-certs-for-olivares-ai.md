---
title: "Harden reverse-proxy TLS with HSTS, OCSP stapling, and mTLS client certificates for Olivares AI"
description: >-
  Layer strict TLS 1.3 cipher suites, HSTS, OCSP stapling, and enterprise PKI
  mutual TLS client-certificate authentication on NGINX, Envoy, or HAProxy in
  front of self-hosted Olivares AI without breaking WebSocket, SSE, or OIDC (Olivares AI Business)
  callback flows.
---

Self-hosted **Olivares AI** ships with TLS enabled by default on port `8443`,
and enterprise teams frequently place a hardened reverse proxy (**NGINX**,
**Envoy**, or **HAProxy**) on port `443` in front of it. This guide adds strict
TLS 1.3 enforcement, HTTP Strict Transport Security (HSTS), OCSP stapling, and
enterprise PKI mutual TLS (mTLS) client-certificate verification at the proxy
layer while keeping WebSocket terminals, Server-Sent Events (SSE), passkeys, and
OIDC (Olivares AI Business) single sign-on working cleanly.

:::note[Separation of transport layers]
Reverse-proxy mTLS authenticates human browsers and API clients at the perimeter
before traffic reaches Olivares AI. Keep Olivares AI's own loopback TLS active
on `127.0.0.1:8443` and verify the upstream hop against Olivares AI's CA
certificate. For remote edge collectors in Olivares AI Business, continue to use
the dedicated gRPC listener (`8444`) with `--grpc-client-ca`. No undocumented
Olivares AI flags are required.
:::

## 1. Prepare Olivares AI behind the reverse proxy

Configure Olivares AI in `/etc/olivares/olivares.env` so the engine listens only
on loopback, knows its canonical public origin, and trusts forwarded headers
strictly from the local proxy:

```ini
OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"
OLIVARES_PUBLIC_URL="https://olivares.example.com"
OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"
```

Export Olivares AI's local CA certificate so the proxy can verify the upstream
TLS connection (`proxy_ssl_verify on`):

```bash
curl -k https://127.0.0.1:8443/v1/server/ca.crt -o /etc/nginx/tls/olivares-ca.crt
openssl x509 -in /etc/nginx/tls/olivares-ca.crt -noout -fingerprint -sha256
```

Compare the SHA-256 fingerprint with the server's `/trust` page before enabling
the proxy.

## Control matrix

| Control | Proxy setting | Operational impact on Olivares AI |
|---|---|---|
| Strict TLS 1.3 | `TLSv1.3` only (or TLS 1.2 AEAD fallback if required) | Eliminates weak CBC/RSA key exchange without affecting modern browsers or CLI clients |
| HSTS | `Strict-Transport-Security: max-age=63072000; includeSubDomains` | Prevents downgrade attacks; omit `preload` for private internal domains |
| OCSP stapling | `ssl_stapling on` + verified issuer chain + DNS resolver | Cuts handshake latency and avoids client-side OCSP leaks in restricted networks |
| Client mTLS | `ssl_client_certificate` + CRL + `ssl_verify_client` | Blocks unauthenticated devices before requests reach `/v1/*` or the console |
| Streaming preservation | HTTP/1.1 upstream, `Upgrade`/`Connection`, buffering off, `1h` read timeout | Prevents live terminals (WebSocket) and event streams (SSE) from stalling or dropping |

## 2. Option A: Hardened NGINX configuration

Extend the upstream-verified pattern from `deploy/reverse-proxy/nginx.conf` with
TLS 1.3, OCSP stapling, HSTS, and enterprise PKI mTLS:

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

    # Strict TLS 1.3 transport hardening
    ssl_protocols TLSv1.3;
    ssl_prefer_server_ciphers off;
    ssl_session_timeout 10m;
    ssl_session_cache shared:OLIVARES_TLS:10m;
    ssl_session_tickets off;

    # OCSP stapling (requires full issuer chain and reachable internal/public resolver)
    ssl_stapling on;
    ssl_stapling_verify on;
    ssl_trusted_certificate /etc/nginx/tls/issuer-chain.pem;
    resolver 10.200.0.53 valid=300s;
    resolver_timeout 5s;

    # Enterprise PKI mutual TLS
    ssl_client_certificate /etc/nginx/tls/enterprise-client-ca.pem;
    ssl_crl                /etc/nginx/tls/enterprise-client-ca.crl;
    ssl_verify_client      optional;
    ssl_verify_depth       2;

    # HSTS (add ; preload only if olivares.example.com is a public domain intended for HSTS preloading)
    add_header Strict-Transport-Security "max-age=63072000; includeSubDomains" always;
    add_header X-Content-Type-Options "nosniff" always;

    client_max_body_size 64m;

    # Enforce client certificate across console and API routes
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

:::tip[Why `ssl_verify_client optional` with an explicit `403` check?]
Setting `ssl_verify_client on` rejects connections during the TLS handshake,
which works well when every browser and automation client holds a valid
corporate certificate. Using `optional` with an explicit
`if ($ssl_client_verify != SUCCESS) { return 403; }` lets you carve out narrow
location blocks for load-balancer health probes or back-channel webhooks when
needed, while still denying all other traffic before it reaches Olivares AI.
:::

## 3. Option B: Hardened Envoy Proxy configuration

In **Envoy**, enforce TLS 1.3 and client-certificate validation in
`DownstreamTlsContext`, attach a pre-fetched OCSP staple (`ocsp_staple`), and
enable WebSocket upgrades with an unbounded streaming timeout:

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

On the `HttpConnectionManager` and route configuration:

- Add `upgrade_configs: [{ upgrade_type: websocket }]`.
- Set `timeout: 0s` on streaming routes so SSE and interactive terminal sessions
  are not terminated mid-stream.
- Add `Strict-Transport-Security: max-age=63072000; includeSubDomains` under
  `response_headers_to_add`.
- Configure an `UpstreamTlsContext` targeting `127.0.0.1:8443` with
  `sni: olivares.example.com` and `trusted_ca: /etc/envoy/tls/olivares-ca.crt`.

## 4. Option C: Hardened HAProxy configuration

In **HAProxy**, terminate TLS 1.3 with client-certificate verification and OCSP
stapling (using `.pem.ocsp` sidecar files refreshed by your certificate manager)
and set a dedicated `timeout tunnel` for WebSocket traffic:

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

## 5. Preserving WebSocket, SSE, and OIDC callback flows (OIDC: Olivares AI Business)

Hardened proxies commonly break interactive consoles or SSO callbacks if
streaming and header semantics are overlooked:

- **WebSocket terminals:** Keep `proxy_http_version 1.1`, `Upgrade`, and
  `Connection` headers on the upstream hop. Do not force HTTP/2 between the
  proxy and `127.0.0.1:8443` when forwarding WebSocket upgrades.
- **SSE event streams:** Disable response buffering (`proxy_buffering off` in
  NGINX) and set read/tunnel timeouts to at least `1h`.
- **OIDC (Olivares AI Business) browser callbacks:** Standard browser-based OIDC redirects return to
  `https://olivares.example.com/...` from the user's browser, which automatically
  presents the corporate client certificate. Confirm that `X-Forwarded-Host` and
  `X-Forwarded-Proto` match `OLIVARES_PUBLIC_URL` exactly so the IdP redirect
  URI and WebAuthn passkey origin match.
- **Private PKI and OCSP:** If your internal CA does not publish an OCSP
  responder, disable `ssl_stapling` rather than leaving a failing resolver loop,
  and rely on automated short-lived certificates plus CRL rotation.

## Verification checklist

```bash
# 1. Verify TLS 1.3, OCSP stapling response, and mTLS handshake
openssl s_client -connect olivares.example.com:443 \
  -servername olivares.example.com -tls1_3 -status \
  -cert /path/to/operator-client.crt -key /path/to/operator-client.key </dev/null

# 2. Verify HSTS header with a valid client certificate
curl -fsSI --cert /path/to/operator-client.crt --key /path/to/operator-client.key \
  https://olivares.example.com/ | grep -i strict-transport-security

# 3. Negative test: request without a client certificate must be rejected (403 or TLS alert)
curl -skI https://olivares.example.com/

# 4. Confirm Olivares AI local health
olivares readyz
```

## Troubleshooting

| Symptom | Likely cause | Remediation |
|---|---|---|
| `403 Forbidden` or TLS handshake alert for valid users | Missing intermediate CA in `enterprise-client-ca.pem`, expired CRL, or `ssl_verify_depth` too low | Concatenate root + issuing CA into `enterprise-client-ca.pem`, refresh the CRL, and raise `ssl_verify_depth` to `2` or `3`. |
| `OCSP response: no response sent` in `openssl s_client -status` | Missing `ssl_trusted_certificate`, blocked egress to OCSP responder, or first-request cache miss | Confirm the full issuer chain is configured, verify resolver reachability, and repeat the `openssl` probe once to warm the staple cache. |
| OIDC (Olivares AI Business) callback fails with redirect URI mismatch | `OLIVARES_LOGIN_TRUSTED_PROXIES` missing or `X-Forwarded-Proto` not set to `https` | Set `OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"` and verify `X-Forwarded-Host`/`X-Forwarded-Proto` match `OLIVARES_PUBLIC_URL`. |
| Live terminal disconnects after 60 seconds | Default proxy read or tunnel timeout too short | Increase `proxy_read_timeout` (NGINX) or `timeout tunnel` (HAProxy) to `1h` (`timeout: 0s` in Envoy). |
| SSE updates arrive in bursts or hang | Reverse-proxy response buffering is enabled | Set `proxy_buffering off;` in NGINX and ensure no intermediate WAF buffers `text/event-stream`. |
| `502 Bad Gateway` on upstream HTTPS hop | Proxy does not trust Olivares AI's CA or SNI name mismatches `OLIVARES_PUBLIC_URL` | Re-export `/v1/server/ca.crt`, verify its `/trust` fingerprint, and match `proxy_ssl_name` to `OLIVARES_PUBLIC_URL`. |

## Related documentation

- [Change the port and the certificate](/how-to/change-port-and-certificate/)
- [Harden a deployment](/how-to/security-hardening/)
- SSO and SCIM identity (Olivares AI Business)
- [Where Olivares AI fits with your IdP](/explanation/architecture/where-it-fits-with-your-idp/)
- [Security model](/explanation/security/security-model/)
