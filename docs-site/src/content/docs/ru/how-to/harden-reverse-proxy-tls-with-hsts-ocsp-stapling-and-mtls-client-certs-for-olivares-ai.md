---
title: "Усиление TLS на обратном прокси с помощью HSTS, OCSP stapling и клиентских сертификатов mTLS для Olivares AI"
description: >-
  Настройте строгий TLS 1.3, HSTS, OCSP stapling и взаимную TLS-аутентификацию
  (mTLS) по корпоративной PKI в NGINX, Envoy или HAProxy перед self-hosted
  Olivares AI без нарушения работы WebSocket, SSE и OIDC (Olivares AI Business)-коллбэков.
---

Self-hosted **Olivares AI** поставляется с включённым по умолчанию TLS на порту
`8443`, а корпоративные команды часто размещают перед ним усиленный обратный
прокси (**NGINX**, **Envoy** или **HAProxy**) на порту `443`. Это руководство
добавляет строгий TLS 1.3, HTTP Strict Transport Security (HSTS), OCSP stapling
и взаимную TLS-аутентификацию (mTLS) клиентских сертификатов корпоративной PKI
на уровне прокси, сохраняя стабильную работу WebSocket-терминалов, потоков
Server-Sent Events (SSE), passkey и OIDC (Olivares AI Business) SSO.

:::note[Разделение транспортных слоёв]
mTLS на обратном прокси аутентифицирует браузеры и API-клиенты на периметре до
того, как трафик попадёт в Olivares AI. Сохраняйте собственный loopback-TLS
Olivares AI на `127.0.0.1:8443` и проверяйте upstream-соединение по CA-сертификату
Olivares AI. Для удалённых edge-коллекторов в Olivares AI Business продолжайте
использовать выделенный gRPC-порт (`8444`) с `--grpc-client-ca`. Никакие
недокументированные флаги Olivares AI не требуются.
:::

## 1. Подготовка Olivares AI за обратным прокси

Настройте `/etc/olivares/olivares.env`, чтобы движок слушал только loopback,
знал свой канонический публичный адрес и доверял заголовкам пересылки только от
локального прокси:

```ini
OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"
OLIVARES_PUBLIC_URL="https://olivares.example.com"
OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"
```

Экспортируйте локальный CA-сертификат Olivares AI для проверки upstream-TLS
(`proxy_ssl_verify on`):

```bash
curl -k https://127.0.0.1:8443/v1/server/ca.crt -o /etc/nginx/tls/olivares-ca.crt
openssl x509 -in /etc/nginx/tls/olivares-ca.crt -noout -fingerprint -sha256
```

Сверьте SHA-256 отпечаток со страницей `/trust` сервера перед включением прокси.

## Матрица мер защиты

| Мера | Настройка прокси | Влияние на Olivares AI |
|---|---|---|
| Строгий TLS 1.3 | Только `TLSv1.3` (или резервный AEAD TLS 1.2 при необходимости) | Исключает слабые наборы CBC/RSA без проблем для современных браузеров и CLI |
| HSTS | `Strict-Transport-Security: max-age=63072000; includeSubDomains` | Предотвращает понижение до HTTP; опустите `preload` для внутренних доменов |
| OCSP stapling | `ssl_stapling on` + проверенная цепочка УЦ + DNS-резолвер | Снижает задержку handshake и исключает прямые OCSP-запросы с клиентов |
| Клиентский mTLS | `ssl_client_certificate` + CRL + `ssl_verify_client` | Блокирует неавторизованные устройства до обращения к `/v1/*` и консоли |
| Поддержка потоков | HTTP/1.1 к upstream, `Upgrade`/`Connection`, без буферизации, таймаут `1h` | Предотвращает обрывы WebSocket-терминалов и SSE-потоков событий |

## 2. Вариант A: Усиленная конфигурация NGINX

Дополните проверенный пример из `deploy/reverse-proxy/nginx.conf` параметрами
TLS 1.3, OCSP stapling, HSTS и корпоративного mTLS:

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

    # Строгое усиление TLS 1.3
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

    # Корпоративный PKI mTLS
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

:::tip[Зачем сочетать `ssl_verify_client optional` с явной проверкой `403`?]
Директива `ssl_verify_client on` разрывает соединение на этапе TLS handshake.
Режим `optional` в паре с `if ($ssl_client_verify != SUCCESS) { return 403; }`
позволяет при необходимости выделить узкие location-блоки для проверок
балансировщика, блокируя весь остальной трафик до Olivares AI.
:::

## 3. Вариант B: Усиленная конфигурация Envoy Proxy

В **Envoy** задайте TLS 1.3, проверку клиентского сертификата и предзагруженный
OCSP staple (`ocsp_staple`) в `DownstreamTlsContext`:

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

Дополнительно укажите `upgrade_configs: [{ upgrade_type: websocket }]`,
`timeout: 0s` для потоковых маршрутов, заголовок HSTS в `response_headers_to_add`
и `UpstreamTlsContext` для `127.0.0.1:8443` с `sni: olivares.example.com` и
`trusted_ca: /etc/envoy/tls/olivares-ca.crt`.

## 4. Вариант C: Усиленная конфигурация HAProxy

В **HAProxy** объедините `ssl-min-ver TLSv1.3`, проверку клиентского CA/CRL,
OCSP stapling (через файлы `.pem.ocsp`) и `timeout tunnel 1h`:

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

## 5. Сохранение работы WebSocket, SSE и OIDC-коллбэков (OIDC: Olivares AI Business)

- **WebSocket-терминалы:** Сохраняйте `proxy_http_version 1.1`, `Upgrade` и
  `Connection` на upstream-участке.
- **SSE-потоки событий:** Отключите буферизацию ответов (`proxy_buffering off`)
  и установите таймауты чтения/туннеля не ниже `1h`.
- **Браузерные OIDC (Olivares AI Business)-коллбэки:** Стандартные OIDC-редиректы возвращаются из
  браузера пользователя на `https://olivares.example.com/...`, автоматически
  предъявляя клиентский сертификат. Убедитесь, что `X-Forwarded-Host` и
  `X-Forwarded-Proto` точно соответствуют `OLIVARES_PUBLIC_URL`.
- **Частная PKI без OCSP:** Если внутренний УЦ не публикует OCSP-сервер,
  отключите `ssl_stapling` и используйте короткоживущие сертификаты с регулярным
  обновлением CRL.

## Чек-лист проверки

```bash
# 1. Проверить TLS 1.3, ответ OCSP stapling и mTLS handshake
openssl s_client -connect olivares.example.com:443 \
  -servername olivares.example.com -tls1_3 -status \
  -cert /path/to/operator-client.crt -key /path/to/operator-client.key </dev/null

# 2. Проверить заголовок HSTS с действующим клиентским сертификатом
curl -fsSI --cert /path/to/operator-client.crt --key /path/to/operator-client.key \
  https://olivares.example.com/ | grep -i strict-transport-security

# 3. Негативный тест: запрос без клиентского сертификата должен отклоняться (403 или TLS alert)
curl -skI https://olivares.example.com/

# 4. Проверить локальную готовность Olivares AI
olivares readyz
```

## Устранение неполадок

| Симптом | Вероятная причина | Решение |
|---|---|---|
| `403 Forbidden` или TLS alert для валидного пользователя | Отсутствует промежуточный УЦ в `enterprise-client-ca.pem`, просрочен CRL или мала `ssl_verify_depth` | Объедините корневой и выпускающий УЦ в `enterprise-client-ca.pem`, обновите CRL и увеличьте `ssl_verify_depth`. |
| `OCSP response: no response sent` | Не задан `ssl_trusted_certificate`, закрыт доступ к OCSP или кэш ещё пуст | Укажите полную цепочку УЦ, проверьте резолвер и повторите проверку `openssl` один раз. |
| Ошибка `redirect_uri` при OIDC (Olivares AI Business)-коллбэке | Не задан `OLIVARES_LOGIN_TRUSTED_PROXIES` или `X-Forwarded-Proto` не равен `https` | Установите `OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"` и сверьте заголовки с `OLIVARES_PUBLIC_URL`. |
| Интерактивный терминал рвётся через 60 секунд | Слишком короткий таймаут чтения или туннеля | Увеличьте `proxy_read_timeout` (NGINX) или `timeout tunnel` (HAProxy) до `1h` (`timeout: 0s` в Envoy). |
| SSE-события приходят рывками или зависают | Включена буферизация на прокси или WAF | Задайте `proxy_buffering off;` в NGINX и отключите буферизацию `text/event-stream`. |
| `502 Bad Gateway` на upstream HTTPS | Прокси не доверяет CA Olivares AI или не совпадает SNI | Повторно экспортируйте `/v1/server/ca.crt`, сверьте отпечаток `/trust` и настройте `proxy_ssl_name`. |

## Связанная документация

- [Изменение порта и сертификата](/ru/how-to/change-port-and-certificate/)
- [Усиление защиты развёртывания](/ru/how-to/security-hardening/)
- Идентификация SSO и SCIM (Olivares AI Business)
- [Как Olivares AI взаимодействует с вашим IdP](/ru/explanation/architecture/where-it-fits-with-your-idp/)
- [Модель безопасности](/ru/explanation/security/security-model/)
