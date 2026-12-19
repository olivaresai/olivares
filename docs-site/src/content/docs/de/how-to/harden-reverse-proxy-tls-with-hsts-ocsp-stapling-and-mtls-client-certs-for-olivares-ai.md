---
title: "Reverse-Proxy-TLS mit HSTS, OCSP-Stapling und mTLS-Client-Zertifikaten für Olivares AI härten"
description: >-
  Strenge TLS-1.3-Chiffren, HSTS, OCSP-Stapling und Enterprise-PKI-Mutual-TLS
  (mTLS) auf NGINX, Envoy oder HAProxy vor selbst gehostetem Olivares AI
  einrichten, ohne WebSocket-, SSE- oder OIDC (Olivares AI Business)-Callback-Flüsse zu unterbrechen.
---

Selbst gehostetes **Olivares AI** aktiviert TLS standardmäßig auf Port `8443`.
In Unternehmensumgebungen wird häufig ein gehärteter Reverse Proxy (**NGINX**,
**Envoy** oder **HAProxy**) auf Port `443` vorgeschaltet. Dieser Leitfaden
ergänzt striktes TLS 1.3, HTTP Strict Transport Security (HSTS), OCSP-Stapling
und Mutual TLS (mTLS) mit Client-Zertifikaten aus Ihrer Unternehmens-PKI, ohne
WebSocket-Terminals, Server-Sent Events (SSE), Passkeys oder OIDC (Olivares AI Business)-Anmeldungen zu
beeinträchtigen.

:::note[Trennung der Transportschichten]
Reverse-Proxy-mTLS authentifiziert Browser und API-Clients am Perimeter, bevor
Anfragen Olivares AI erreichen. Behalten Sie das eigene Loopback-TLS von
Olivares AI auf `127.0.0.1:8443` bei und prüfen Sie die Upstream-Verbindung
gegen das CA-Zertifikat von Olivares AI. Für entfernte Edge-Collectoren in
Olivares AI Business nutzen Sie weiterhin den dedizierten gRPC-Listener (`8444`)
mit `--grpc-client-ca`. Es sind keine undokumentierten Olivares AI-Flags nötig.
:::

## 1. Olivares AI hinter dem Reverse Proxy vorbereiten

Konfigurieren Sie `/etc/olivares/olivares.env`, sodass der Dienst nur auf
Loopback lauscht, seine kanonische URL kennt und Weiterleitungs-Header nur vom
lokalen Proxy akzeptiert:

```ini
OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"
OLIVARES_PUBLIC_URL="https://olivares.example.com"
OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"
```

Exportieren Sie das lokale CA-Zertifikat von Olivares AI für die Upstream-Prüfung
(`proxy_ssl_verify on`):

```bash
curl -k https://127.0.0.1:8443/v1/server/ca.crt -o /etc/nginx/tls/olivares-ca.crt
openssl x509 -in /etc/nginx/tls/olivares-ca.crt -noout -fingerprint -sha256
```

Vergleichen Sie den SHA-256-Fingerabdruck mit der Seite `/trust` des Servers,
bevor Sie den Proxy aktivieren.

## Kontrollmatrix

| Maßnahme | Proxy-Konfiguration | Auswirkung auf Olivares AI |
|---|---|---|
| Striktes TLS 1.3 | Nur `TLSv1.3` (oder AEAD-TLS-1.2-Fallback falls erforderlich) | Entfernt schwache CBC/RSA-Schlüsselaustausche ohne Nachteile für moderne Clients |
| HSTS | `Strict-Transport-Security: max-age=63072000; includeSubDomains` | Verhindert Downgrade-Angriffe; `preload` bei rein internen Domänen weglassen |
| OCSP-Stapling | `ssl_stapling on` + geprüfte Zertifikatskette + DNS-Resolver | Reduziert Handshake-Latenz und vermeidet direkte Client-OCSP-Abfragen |
| Client-mTLS | `ssl_client_certificate` + CRL + `ssl_verify_client` | Blockiert unautorisierte Geräte vor `/v1/*` und der Konsole |
| Streaming-Erhalt | HTTP/1.1 zum Upstream, `Upgrade`/`Connection`, Buffering aus, `1h` Timeout | Hält Live-Terminals (WebSocket) und Event-Streams (SSE) stabil |

## 2. Option A: Gehärtete NGINX-Konfiguration

Erweitern Sie das Upstream-geprüfte Beispiel aus `deploy/reverse-proxy/nginx.conf`
um TLS 1.3, OCSP-Stapling, HSTS und Enterprise-PKI-mTLS:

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

    # Strenge TLS-1.3-Härtung
    ssl_protocols TLSv1.3;
    ssl_prefer_server_ciphers off;
    ssl_session_timeout 10m;
    ssl_session_cache shared:OLIVARES_TLS:10m;
    ssl_session_tickets off;

    # OCSP-Stapling
    ssl_stapling on;
    ssl_stapling_verify on;
    ssl_trusted_certificate /etc/nginx/tls/issuer-chain.pem;
    resolver 10.200.0.53 valid=300s;
    resolver_timeout 5s;

    # Enterprise-PKI-mTLS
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

:::tip[Warum `ssl_verify_client optional` mit explizitem `403`?]
Mit `ssl_verify_client on` werden Verbindungen bereits im TLS-Handshake
abgewiesen. `optional` zusammen mit `if ($ssl_client_verify != SUCCESS) { return 403; }`
ermöglicht bei Bedarf eng begrenzte Ausnahmen für Load-Balancer-Healthchecks,
während sämtlicher übriger Verkehr vor Olivares AI blockiert bleibt.
:::

## 3. Option B: Gehärtete Envoy-Proxy-Konfiguration

Erzwingen Sie in **Envoy** TLS 1.3, Client-Zertifikatsprüfung und ein
vorab geladenes OCSP-Staple (`ocsp_staple`) im `DownstreamTlsContext`:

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

Konfigurieren Sie zusätzlich `upgrade_configs: [{ upgrade_type: websocket }]`,
`timeout: 0s` für Streaming-Routen, den HSTS-Header unter
`response_headers_to_add` sowie einen `UpstreamTlsContext` zu `127.0.0.1:8443`
mit `sni: olivares.example.com` und `trusted_ca: /etc/envoy/tls/olivares-ca.crt`.

## 4. Option C: Gehärtete HAProxy-Konfiguration

In **HAProxy** kombinieren Sie `ssl-min-ver TLSv1.3`, Client-CA/CRL-Prüfung,
OCSP-Stapling (über `.pem.ocsp`-Begleitdateien) und `timeout tunnel 1h`:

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

## 5. WebSocket-, SSE- und OIDC-Callback-Flüsse erhalten (OIDC: Olivares AI Business)

- **WebSocket-Terminals:** Behalten Sie `proxy_http_version 1.1`, `Upgrade` und
  `Connection` auf der Upstream-Strecke bei.
- **SSE-Event-Streams:** Deaktivieren Sie Response-Buffering (`proxy_buffering off`)
  und setzen Sie Lese-/Tunnel-Timeouts auf mindestens `1h`.
- **OIDC (Olivares AI Business)-Browser-Callbacks:** Browser-Weiterleitungen des IdP landen über den
  Client-Browser auf `https://olivares.example.com/...` und liefern das
  Client-Zertifikat automatisch mit. Achten Sie darauf, dass `X-Forwarded-Host`
  und `X-Forwarded-Proto` exakt `OLIVARES_PUBLIC_URL` entsprechen.
- **Private PKI ohne OCSP:** Deaktivieren Sie `ssl_stapling`, falls Ihre interne
  CA keinen OCSP-Responder betreibt, und setzen Sie auf kurzlebige Zertifikate
  mit automatischer CRL-Aktualisierung.

## Prüf-Checkliste

```bash
# 1. TLS 1.3, OCSP-Stapling und mTLS-Handshake prüfen
openssl s_client -connect olivares.example.com:443 \
  -servername olivares.example.com -tls1_3 -status \
  -cert /path/to/operator-client.crt -key /path/to/operator-client.key </dev/null

# 2. HSTS-Header mit gültigem Client-Zertifikat prüfen
curl -fsSI --cert /path/to/operator-client.crt --key /path/to/operator-client.key \
  https://olivares.example.com/ | grep -i strict-transport-security

# 3. Negativtest: Anfrage ohne Client-Zertifikat muss abgewiesen werden (403 oder TLS-Alert)
curl -skI https://olivares.example.com/

# 4. Lokale Olivares AI-Bereitschaft prüfen
olivares readyz
```

## Fehlerbehebung

| Symptom | Wahrscheinliche Ursache | Behebung |
|---|---|---|
| `403 Forbidden` oder TLS-Alert trotz gültigem Zertifikat | Fehlende Zwischen-CA in `enterprise-client-ca.pem`, abgelaufene CRL oder zu kleine `ssl_verify_depth` | Root- und Aussteller-CA in `enterprise-client-ca.pem` kombinieren, CRL erneuern und `ssl_verify_depth` erhöhen. |
| `OCSP response: no response sent` | Fehlende `ssl_trusted_certificate`, blockierter OCSP-Zugriff oder kalter Cache | Vollständige Ausstellerkette konfigurieren, Resolver prüfen und `openssl`-Test einmal wiederholen. |
| OIDC (Olivares AI Business)-Callback meldet Redirect-URI-Fehler | `OLIVARES_LOGIN_TRUSTED_PROXIES` fehlt oder `X-Forwarded-Proto` nicht `https` | `OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"` setzen und Header gegen `OLIVARES_PUBLIC_URL` prüfen. |
| Live-Terminal bricht nach 60 Sekunden ab | Standard-Read- oder Tunnel-Timeout zu kurz | `proxy_read_timeout` (NGINX) bzw. `timeout tunnel` (HAProxy) auf `1h` setzen (`timeout: 0s` in Envoy). |
| SSE-Ereignisse hängen oder kommen verzögert | Proxy-Buffering ist aktiv | `proxy_buffering off;` setzen und Buffering für `text/event-stream` in WAFs deaktivieren. |
| `502 Bad Gateway` zur Upstream-Instanz | Proxy vertraut der Olivares AI-CA nicht oder SNI weicht ab | `/v1/server/ca.crt` neu exportieren, `/trust`-Fingerabdruck prüfen und `proxy_ssl_name` anpassen. |

## Weiterführende Dokumentation

- [Port und Zertifikat ändern](/de/how-to/change-port-and-certificate/)
- [Eine Bereitstellung härten](/de/how-to/security-hardening/)
- SSO- und SCIM-Identität (Olivares AI Business)
- [Wie Olivares AI mit Ihrem IdP zusammenspielt](/de/explanation/architecture/where-it-fits-with-your-idp/)
- [Sicherheitsmodell](/de/explanation/security/security-model/)
