---
title: "Durcir TLS sur reverse proxy avec HSTS, OCSP stapling et certificats clients mTLS pour Olivares AI"
description: >-
  Déployez TLS 1.3 strict, HSTS, OCSP stapling et l'authentification mutuelle
  mTLS basée sur votre PKI d'entreprise avec NGINX, Envoy ou HAProxy devant
  Olivares AI auto-hébergé sans casser WebSocket, SSE ni les callbacks OIDC (Olivares AI Business).
---

**Olivares AI** auto-hébergé active TLS par défaut sur le port `8443`, et les
équipes d'entreprise placent souvent un reverse proxy durci (**NGINX**,
**Envoy** ou **HAProxy**) sur le port `443`. Ce guide ajoute TLS 1.3 strict,
HTTP Strict Transport Security (HSTS), l'OCSP stapling et l'authentification
mutuelle TLS (mTLS) par certificats clients PKI sans interrompre les terminaux
WebSocket, les flux Server-Sent Events (SSE), les passkeys ni l'authentification
OIDC (Olivares AI Business).

:::note[Séparation des couches de transport]
Le mTLS du reverse proxy authentifie les navigateurs et clients API en périphérie
avant que le trafic n'atteigne Olivares AI. Conservez le TLS loopback propre à
Olivares AI sur `127.0.0.1:8443` et vérifiez le saut upstream avec l'autorité de
certification d'Olivares AI. Pour les collecteurs distants d'Olivares AI
Business, continuez d'utiliser le port gRPC dédié (`8444`) avec
`--grpc-client-ca`. Aucune option non documentée d'Olivares AI n'est nécessaire.
:::

## 1. Préparer Olivares AI derrière le reverse proxy

Configurez `/etc/olivares/olivares.env` afin que le moteur écoute uniquement sur
loopback, connaisse son origine publique canonique et n'accepte les en-têtes
relayés que depuis le proxy local :

```ini
OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"
OLIVARES_PUBLIC_URL="https://olivares.example.com"
OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"
```

Exportez le certificat CA local d'Olivares AI pour activer la vérification TLS
upstream (`proxy_ssl_verify on`) :

```bash
curl -k https://127.0.0.1:8443/v1/server/ca.crt -o /etc/nginx/tls/olivares-ca.crt
openssl x509 -in /etc/nginx/tls/olivares-ca.crt -noout -fingerprint -sha256
```

Comparez l'empreinte SHA-256 avec la page `/trust` du serveur avant d'activer le
proxy.

## Matrice de contrôles

| Contrôle | Réglage du proxy | Impact opérationnel sur Olivares AI |
|---|---|---|
| TLS 1.3 strict | `TLSv1.3` uniquement (ou repli TLS 1.2 AEAD si requis) | Élimine les suites CBC/RSA faibles sans gêner les navigateurs modernes ni la CLI |
| HSTS | `Strict-Transport-Security: max-age=63072000; includeSubDomains` | Empêche la rétrogradation HTTP ; omettez `preload` sur les domaines internes privés |
| OCSP stapling | `ssl_stapling on` + chaîne émettrice vérifiée + résolveur DNS | Réduit la latence TLS et évite les appels OCSP directs depuis les postes clients |
| mTLS client | `ssl_client_certificate` + CRL + `ssl_verify_client` | Bloque les appareils non authentifiés avant `/v1/*` et la console |
| Préservation du streaming | HTTP/1.1 vers l'upstream, `Upgrade`/`Connection`, buffering désactivé, timeout `1h` | Maintient les terminaux WebSocket et flux SSE sans coupure |

## 2. Option A : Configuration NGINX durcie

Étendez l'exemple vérifié `deploy/reverse-proxy/nginx.conf` avec TLS 1.3, OCSP
stapling, HSTS et mTLS d'entreprise :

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

    # Durcissement strict TLS 1.3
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

    # mTLS sur PKI d'entreprise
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

:::tip[Pourquoi `ssl_verify_client optional` avec un refus explicite `403` ?]
`ssl_verify_client on` rejette la connexion dès le handshake TLS. Utiliser
`optional` combiné à `if ($ssl_client_verify != SUCCESS) { return 403; }` permet
de réserver des emplacements précis pour les sondes de répartiteur de charge si
nécessaire, tout en bloquant tout autre trafic avant Olivares AI.
:::

## 3. Option B : Configuration Envoy Proxy durcie

Dans **Envoy**, imposez TLS 1.3, la validation du certificat client et l'OCSP
staple (`ocsp_staple`) dans `DownstreamTlsContext` :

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

Ajoutez `upgrade_configs: [{ upgrade_type: websocket }]`, `timeout: 0s` sur les
routes de streaming, l'en-tête HSTS dans `response_headers_to_add`, ainsi qu'un
`UpstreamTlsContext` vers `127.0.0.1:8443` avec `sni: olivares.example.com` et
`trusted_ca: /etc/envoy/tls/olivares-ca.crt`.

## 4. Option C : Configuration HAProxy durcie

Dans **HAProxy**, associez `ssl-min-ver TLSv1.3`, vérification CA/CRL client,
OCSP stapling (via fichiers `.pem.ocsp`) et `timeout tunnel 1h` :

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

## 5. Préserver WebSocket, SSE et les callbacks OIDC (OIDC: Olivares AI Business)

- **Terminaux WebSocket :** Conservez `proxy_http_version 1.1`, `Upgrade` et
  `Connection` sur le saut upstream.
- **Flux SSE :** Désactivez le buffering (`proxy_buffering off`) et réglez les
  délais de lecture/tunnel sur au moins `1h`.
- **Callbacks OIDC (Olivares AI Business) navigateur :** Les redirections OIDC reviennent depuis le
  navigateur de l'utilisateur vers `https://olivares.example.com/...` en
  présentant automatiquement le certificat client. Vérifiez que
  `X-Forwarded-Host` et `X-Forwarded-Proto` correspondent exactement à
  `OLIVARES_PUBLIC_URL`.
- **PKI privée sans OCSP :** Désactivez `ssl_stapling` si votre CA interne ne
  publie pas de répondeur OCSP et privilégiez des certificats courts avec
  rotation de CRL.

## Liste de vérification

```bash
# 1. Vérifier TLS 1.3, la réponse OCSP stapling et le handshake mTLS
openssl s_client -connect olivares.example.com:443 \
  -servername olivares.example.com -tls1_3 -status \
  -cert /path/to/operator-client.crt -key /path/to/operator-client.key </dev/null

# 2. Vérifier l'en-tête HSTS avec un certificat client valide
curl -fsSI --cert /path/to/operator-client.crt --key /path/to/operator-client.key \
  https://olivares.example.com/ | grep -i strict-transport-security

# 3. Test négatif : une requête sans certificat client doit être rejetée (403 ou alerte TLS)
curl -skI https://olivares.example.com/

# 4. Vérifier la disponibilité locale d'Olivares AI
olivares readyz
```

## Dépannage

| Symptôme | Cause probable | Résolution |
|---|---|---|
| `403 Forbidden` ou alerte TLS malgré un certificat valide | CA intermédiaire manquante dans `enterprise-client-ca.pem`, CRL expirée ou `ssl_verify_depth` trop faible | Concaténez CA racine et émettrice dans `enterprise-client-ca.pem`, mettez à jour la CRL et augmentez `ssl_verify_depth`. |
| `OCSP response: no response sent` | `ssl_trusted_certificate` manquant, sortie OCSP bloquée ou cache froid | Configurez la chaîne complète, vérifiez le résolveur et relancez le test `openssl` une fois. |
| Échec du callback OIDC (Olivares AI Business) (`redirect_uri`) | `OLIVARES_LOGIN_TRUSTED_PROXIES` absent ou `X-Forwarded-Proto` différent de `https` | Définissez `OLIVARES_LOGIN_TRUSTED_PROXIES="127.0.0.1/32"` et vérifiez les en-têtes face à `OLIVARES_PUBLIC_URL`. |
| Déconnexion du terminal en direct après 60 secondes | Timeout de lecture ou de tunnel trop court | Passez `proxy_read_timeout` (NGINX) ou `timeout tunnel` (HAProxy) à `1h` (`timeout: 0s` dans Envoy). |
| Événements SSE reçus par rafales ou figés | Le buffering proxy ou WAF est activé | Activez `proxy_buffering off;` dans NGINX et désactivez le buffering `text/event-stream`. |
| `502 Bad Gateway` sur le saut HTTPS upstream | Le proxy ne fait pas confiance à la CA Olivares AI ou le SNI diverge | Réexportez `/v1/server/ca.crt`, contrôlez l'empreinte `/trust` et alignez `proxy_ssl_name`. |

## Documentation connexe

- [Changer le port et le certificat](/fr/how-to/change-port-and-certificate/)
- [Durcir un déploiement](/fr/how-to/security-hardening/)
- Identité SSO et SCIM (Olivares AI Business)
- [Place d'Olivares AI avec votre IdP](/fr/explanation/architecture/where-it-fits-with-your-idp/)
- [Modèle de sécurité](/fr/explanation/security/security-model/)
