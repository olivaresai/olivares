---
title: "Endurecer TLS en proxy inverso con HSTS, OCSP stapling y certificados cliente mTLS para Olivares AI"
description: >-
  Configura TLS 1.3 estricto, HSTS, OCSP stapling y autenticación mTLS con
  certificados de cliente de tu PKI corporativa en NGINX, Envoy o HAProxy frente
  a Olivares AI autoalojado sin romper WebSocket, SSE ni callbacks OIDC (Olivares AI Business).
---

**Olivares AI** autoalojado habilita TLS de forma predeterminada en el puerto
`8443`, y los equipos empresariales suelen colocar un proxy inverso endurecido
(**NGINX**, **Envoy** o **HAProxy**) en el puerto `443`. Esta guía añade TLS 1.3
estricto, HTTP Strict Transport Security (HSTS), OCSP stapling y autenticación
mutua TLS (mTLS) respaldada por PKI corporativa en el proxy sin interrumpir
terminales WebSocket, flujos Server-Sent Events (SSE), passkeys ni el inicio de
sesión único OIDC (Olivares AI Business).

:::note[Separación de capas de transporte]
El mTLS del proxy inverso autentica navegadores y clientes API en el perímetro
antes de que el tráfico alcance Olivares AI. Mantén activo el TLS interno de
Olivares AI en `127.0.0.1:8443` y verifica el salto upstream con la CA de
Olivares AI. Para colectores remotos en Olivares AI Business, sigue utilizando
el puerto gRPC dedicado (`8444`) con `--grpc-client-ca`. No se requiere ningún
parámetro no documentado en Olivares AI.
:::

## 1. Preparar Olivares AI detrás del proxy inverso

Configura `/etc/olivares/olivares.env` para que el motor escuche únicamente en
loopback, conozca su origen público canónico y confíe en las cabeceras reenviadas
solo desde el proxy local:

```ini
OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"
OLIVARES_PUBLIC_URL="https://olivares.example.com"
OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"
```

Exporta el certificado de la CA local de Olivares AI para que el proxy verifique
el salto TLS hacia el upstream (`proxy_ssl_verify on`):

```bash
curl -k https://127.0.0.1:8443/v1/server/ca.crt -o /etc/nginx/tls/olivares-ca.crt
openssl x509 -in /etc/nginx/tls/olivares-ca.crt -noout -fingerprint -sha256
```

Compara la huella SHA-256 con la página `/trust` del servidor antes de activar
el proxy.

## Matriz de controles

| Control | Ajuste en el proxy | Impacto operativo en Olivares AI |
|---|---|---|
| TLS 1.3 estricto | Solo `TLSv1.3` (o respaldo TLS 1.2 AEAD si es imprescindible) | Elimina suites CBC/RSA débiles sin afectar a navegadores modernos ni a la CLI |
| HSTS | `Strict-Transport-Security: max-age=63072000; includeSubDomains` | Evita ataques de degradación; omite `preload` en dominios privados internos |
| OCSP stapling | `ssl_stapling on` + cadena emisora verificada + resolver DNS | Reduce la latencia del handshake y evita consultas OCSP directas desde el cliente |
| mTLS de cliente | `ssl_client_certificate` + CRL + `ssl_verify_client` | Bloquea dispositivos no autorizados antes de llegar a `/v1/*` o a la consola |
| Preservación de streaming | HTTP/1.1 al upstream, `Upgrade`/`Connection`, sin búfer, timeout `1h` | Evita cortes en terminales WebSocket y flujos de eventos SSE |

## 2. Opción A: Configuración endurecida de NGINX

Amplía el ejemplo verificado de `deploy/reverse-proxy/nginx.conf` con TLS 1.3,
OCSP stapling, HSTS y mTLS corporativo:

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

    # Endurecimiento estricto TLS 1.3
    ssl_protocols TLSv1.3;
    ssl_prefer_server_ciphers off;
    ssl_session_timeout 10m;
    ssl_session_cache shared:OLIVARES_TLS:10m;
    ssl_session_tickets off;

    # OCSP stapling
    ssl_stapling on;
    ssl_stapling_verify on;
    ssl_trusted_certificate /etc/nginx/tls/issuer-chain.pem;
    resolver 10.200.0.53 valid=300s;
    resolver_timeout 5s;

    # mTLS con PKI empresarial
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

:::tip[Por qué usar `ssl_verify_client optional` con comprobación `403`]
`ssl_verify_client on` rechaza la conexión en el propio handshake TLS. Usar
`optional` junto con `if ($ssl_client_verify != SUCCESS) { return 403; }`
permite abrir ubicaciones mínimas para sondas de balanceadores si es necesario,
manteniendo bloqueado todo el resto del tráfico antes de alcanzar Olivares AI.
:::

## 3. Opción B: Configuración endurecida de Envoy Proxy

En **Envoy**, aplica TLS 1.3, validación de certificado cliente y OCSP staple
precargado (`ocsp_staple`) en `DownstreamTlsContext`:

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

Añade `upgrade_configs: [{ upgrade_type: websocket }]`, `timeout: 0s` en rutas
de streaming, la cabecera HSTS en `response_headers_to_add` y un
`UpstreamTlsContext` hacia `127.0.0.1:8443` con `sni: olivares.example.com` y
`trusted_ca: /etc/envoy/tls/olivares-ca.crt`.

## 4. Opción C: Configuración endurecida de HAProxy

En **HAProxy**, combina `ssl-min-ver TLSv1.3`, verificación de CA/CRL de cliente,
OCSP stapling (mediante archivos `.pem.ocsp`) y `timeout tunnel 1h`:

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

## 5. Preservar WebSocket, SSE y callbacks OIDC (OIDC: Olivares AI Business)

- **Terminales WebSocket:** Conserva `proxy_http_version 1.1`, `Upgrade` y
  `Connection` hacia el upstream.
- **Flujos SSE:** Desactiva el almacenamiento en búfer (`proxy_buffering off`) y
  fija timeouts de lectura/túnel de al menos `1h`.
- **Callbacks OIDC (Olivares AI Business) en navegador:** Las redirecciones OIDC regresan desde el
  navegador del usuario a `https://olivares.example.com/...` presentando el
  certificado cliente automáticamente. Verifica que `X-Forwarded-Host` y
  `X-Forwarded-Proto` coincidan exactamente con `OLIVARES_PUBLIC_URL`.
- **PKI privada sin OCSP:** Desactiva `ssl_stapling` si tu CA interna no expone
  un servidor OCSP y utiliza certificados de vida corta con rotación de CRL.

## Lista de verificación

```bash
# 1. Verificar TLS 1.3, respuesta OCSP stapling y handshake mTLS
openssl s_client -connect olivares.example.com:443 \
  -servername olivares.example.com -tls1_3 -status \
  -cert /path/to/operator-client.crt -key /path/to/operator-client.key </dev/null

# 2. Verificar la cabecera HSTS con certificado cliente válido
curl -fsSI --cert /path/to/operator-client.crt --key /path/to/operator-client.key \
  https://olivares.example.com/ | grep -i strict-transport-security

# 3. Prueba negativa: petición sin certificado cliente debe rechazarse (403 o alerta TLS)
curl -skI https://olivares.example.com/

# 4. Comprobar la salud local de Olivares AI
olivares readyz
```

## Resolución de problemas

| Síntoma | Causa probable | Solución |
|---|---|---|
| `403 Forbidden` o alerta TLS con certificado válido | Falta CA intermedia en `enterprise-client-ca.pem`, CRL caducada o `ssl_verify_depth` bajo | Concatena la CA raíz y emisora en `enterprise-client-ca.pem`, renueva la CRL y sube `ssl_verify_depth`. |
| `OCSP response: no response sent` | Falta `ssl_trusted_certificate`, salida bloqueada hacia el OCSP o caché fría | Configura la cadena emisora completa, verifica el resolver y repite una vez la prueba con `openssl`. |
| Fallo de `redirect_uri` en callback OIDC (Olivares AI Business) | Falta `OLIVARES_LOGIN_TRUSTED_PROXIES` o `X-Forwarded-Proto` no es `https` | Configura `OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"` y valida las cabeceras frente a `OLIVARES_PUBLIC_URL`. |
| La terminal en vivo se corta a los 60 segundos | Timeout de lectura o túnel demasiado corto | Sube `proxy_read_timeout` (NGINX) o `timeout tunnel` (HAProxy) a `1h` (`timeout: 0s` en Envoy). |
| Los eventos SSE llegan en ráfagas o se bloquean | El proxy o WAF aplica buffering a `text/event-stream` | Configura `proxy_buffering off;` en NGINX y desactiva el buffering SSE en el WAF. |
| `502 Bad Gateway` en el salto HTTPS upstream | El proxy no confía en la CA de Olivares AI o el SNI no coincide | Vuelve a exportar `/v1/server/ca.crt`, verifica la huella en `/trust` y alinea `proxy_ssl_name`. |

## Documentación relacionada

- [Cambiar el puerto y el certificado](/es/how-to/change-port-and-certificate/)
- [Endurecer una implementación](/es/how-to/security-hardening/)
- Identidad SSO y SCIM (Olivares AI Business)
- [Dónde encaja Olivares AI con tu IdP](/es/explanation/architecture/where-it-fits-with-your-idp/)
- [Modelo de seguridad](/es/explanation/security/security-model/)
