---
title: "Configurar paquetes de CA personalizados y proxies TLS salientes corporativos"
description: >-
  Playbook empresarial para confiar en CA raíz corporativas privadas en Linux,
  systemd y contenedores, configurar reglas salientes HTTPS_PROXY y NO_PROXY y
  mantener una verificación TLS estricta en conectores, proveedores y sesiones aisladas.
---

## Resumen ejecutivo

Use este playbook para ejecutar Olivares AI detrás de un proxy HTTPS saliente corporativo o frente a servicios internos firmados por una Autoridad de Certificación (CA) empresarial privada sin desactivar la verificación TLS. Instalar su CA raíz corporativa en el almacén de confianza del host Linux (o apuntar `SSL_CERT_FILE` a un paquete de raíces combinado) propaga automáticamente la confianza al motor de Olivares AI, los proveedores de modelos, los conectores, la federación OIDC y las sesiones aisladas de agentes, mientras que `HTTPS_PROXY` y `NO_PROXY` enrutan el tráfico saliente a través de su proxy corporativo sin interrumpir el tráfico de control local.

## Arquitectura: cómo resuelve Olivares AI las raíces CA y los proxies salientes

Olivares AI verifica los certificados TLS por defecto en cada conexión saliente y nunca habilita `InsecureSkipVerify`, salvo que un operador lo active explícitamente en un ejecutor concreto o en una bandera CLI de desarrollo.

| Componente | Resolución del almacén de confianza | Comportamiento de proxy saliente |
|---|---|---|
| **Motor de Olivares AI** (conectores, proveedores de modelos, webhooks) | Raíces del sistema Linux de `crypto/x509` de Go (`/etc/ssl/certs/ca-certificates.crt`, `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem`, `/etc/ssl/cert.pem`, etc.) o `SSL_CERT_FILE` / `SSL_CERT_DIR`. | Respeta `HTTPS_PROXY`, `HTTP_PROXY` y `NO_PROXY` (en mayúsculas o minúsculas) mediante `http.ProxyFromEnvironment` de Go. |
| **OIDC / Federación** (Olivares AI Business) | Lee los archivos y directorios de confianza del host (o `SSL_CERT_FILE` / `SSL_CERT_DIR`) y vigila tamaño y marca temporal para que las raíces actualizadas entren en vigor. | Respeta las variables estándar de entorno de proxy. |
| **Sesiones aisladas de agentes** (proxy de salida por sesión) | Lee `SSL_CERT_FILE` (o el primer paquete de confianza del sistema Linux), añade la CA efímera del proxy de la ejecución y escribe un archivo de confianza modo `0600` exportado al proceso hijo mediante `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE` y `GIT_SSL_CAINFO`. | Las sesiones se ejecutan en un namespace de red aislado detrás del proxy de sesión del motor, que bloquea loopback, direcciones del host, puentes de contenedores y `169.254.169.254`. |
| **Asistente ACME DNS-01** | Hereda `SSL_CERT_FILE` y `SSL_CERT_DIR` del entorno del motor. | Hereda `HTTPS_PROXY`, `HTTP_PROXY` y `NO_PROXY` del entorno del motor. |
| **CLI (`olivares`)** | Usa el almacén del sistema, `--ca-cert <ruta>` o fijación de SPKI hoja (`--pin-sha256`). | Respeta `HTTPS_PROXY` / `NO_PROXY`. |
| **Ejecutores de despliegue** (Kubernetes, Nomad, Docker remoto; Olivares AI Business) | Usa las raíces del sistema o rutas PEM explícitas `ca_file` / `remote_ca_file` / `status_ca_file` en la configuración del ejecutor. | Respeta las variables de proxy del entorno salvo exclusión en `NO_PROXY`. |

## Requisitos previos

Antes de empezar, prepare:

1. **Certificados de CA corporativa en formato PEM** (`.crt` o `.pem` con bloques `-----BEGIN CERTIFICATE-----`: CA raíz y cualquier CA intermedia necesaria, nunca claves privadas).
2. **URL del proxy corporativo** (por ejemplo `http://proxy.corp.example:3128`) y la lista exacta de nombres de host, dominios y CIDRs internos que deben omitir el proxy.
3. **Privilegios de administración del host** (`sudo`) para actualizar los almacenes de CA del sistema y editar `/etc/olivares/olivares.env` (en instalaciones empaquetadas con systemd/OpenRC) o montajes de volumen (en Docker/Compose).

## Paso 1: Instalar la CA raíz corporativa en el almacén de confianza del host Linux

Actualizar el almacén de confianza del sistema operativo es el enfoque más limpio porque conserva las CA públicas junto con su CA empresarial privada y es heredado automáticamente por el motor, la federación y los proxies de salida de sesión.

### Debian y Ubuntu

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo chmod 0644 /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

Esto reconstruye `/etc/ssl/certs/ca-certificates.crt`.

### RHEL, Rocky Linux, AlmaLinux y Fedora

```bash
sudo cp corp-root-ca.pem /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo chmod 0644 /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo update-ca-trust extract
```

Esto reconstruye `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem` (y `/etc/pki/tls/certs/ca-bundle.crt`).

### Alpine Linux (OpenRC)

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

Esto actualiza `/etc/ssl/cert.pem`.

## Paso 2: Configurar `SSL_CERT_FILE` y proxies salientes para systemd u OpenRC

Las instalaciones empaquetadas leen las variables de entorno del operador desde `/etc/olivares/olivares.env` (propietario `root:olivares`, conservado entre actualizaciones).

:::caution[`SSL_CERT_FILE` reemplaza el paquete CA predeterminado del sistema]
Establecer `SSL_CERT_FILE` indica a `crypto/x509` de Go y al proxy de salida de sesión que lean **únicamente** ese archivo en lugar del paquete CA del sistema operativo. Si el motor contacta tanto hosts internos (firmados por su CA corporativa) como destinos públicos (como `api.anthropic.com` o `api.github.com`) sin un proxy de inspección TLS que vuelva a firmar el tráfico público, concatene primero el paquete del sistema operativo y su CA corporativa en un solo archivo PEM combinado.
:::

### Crear un paquete CA combinado (cuando use `SSL_CERT_FILE`)

```bash
# Ejemplo en Debian/Ubuntu (en familia RHEL use /etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem)
sudo install -d -m 0755 /etc/olivares/certs
sudo sh -c 'cat /etc/ssl/certs/ca-certificates.crt /usr/local/share/ca-certificates/corp-root-ca.crt > /etc/olivares/certs/ca-bundle.pem'
sudo chmod 0644 /etc/olivares/certs/ca-bundle.pem
```

### Añadir variables de proxy y confianza en `/etc/olivares/olivares.env`

Edite `/etc/olivares/olivares.env` y configure su proxy corporativo y las exclusiones `NO_PROXY`:

```dotenv
# Opcional: definir solo si utiliza un paquete combinado propio en lugar del almacén del SO
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem

# Proxy saliente corporativo
HTTPS_PROXY=http://proxy.corp.example:3128
HTTP_PROXY=http://proxy.corp.example:3128
https_proxy=http://proxy.corp.example:3128
http_proxy=http://proxy.corp.example:3128

# Excluir siempre loopback e infraestructura interna que no debe pasar por el proxy
NO_PROXY=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
no_proxy=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
```

Reinicie el servicio para aplicar los cambios:

```bash
sudo systemctl restart olivares
sudo systemctl status olivares --no-pager
```

## Paso 3: Configurar paquetes CA personalizados y proxies en despliegues con contenedores

En despliegues con Docker o Docker Compose, monte su paquete CA combinado en modo solo lectura dentro del contenedor y pase `SSL_CERT_FILE`, `HTTPS_PROXY` y `NO_PROXY` como variables de entorno:

```yaml
services:
  olivares:
    environment:
      SSL_CERT_FILE: /etc/olivares/certs/ca-bundle.pem
      HTTPS_PROXY: http://proxy.corp.example:3128
      HTTP_PROXY: http://proxy.corp.example:3128
      NO_PROXY: localhost,127.0.0.1,::1,.corp.example,postgres
    volumes:
      - /etc/olivares/certs/ca-bundle.pem:/etc/olivares/certs/ca-bundle.pem:ro
```

Si ejecuta sesiones nativas dentro de un contenedor, conserve el mapeo del dispositivo `/dev/net/tun` tal como se documenta en [Desplegar con Docker](/es/how-to/docker-deployment/) y [Destinos de red por herramienta](/es/reference/network-destinations/) para que el proxy de salida por sesión mantenga el aislamiento de namespace heredando el `SSL_CERT_FILE` montado.

## Paso 4: Configurar clientes CLI, colectores y TLS entrante del motor

- **Confianza de la CLI hacia el motor**: Pase `--ca-cert /ruta/a/corp-root-ca.pem` (o fije el certificado hoja con `--pin-sha256 <hash>`) al iniciar sesión con `olivares login`. Evite `--insecure` fuera del desarrollo local.
- **Servir su certificado corporativo en la consola**: Suba la cadena del servidor y su clave privada con `olivares certificate upload --cert chain.pem --key server-key.pem`, o fíjelos en `/etc/olivares/olivares.env` mediante `OLIVARES_EXTRA_ARGS=--tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key`. Consulte [Cambiar el puerto y el certificado](/es/how-to/change-port-and-certificate/).
- **TLS mutuo para colectores (Olivares AI Business)**: Pase `--grpc-client-ca /ruta/a/collector-ca.pem` al núcleo para que los colectores remotos se autentiquen con certificados de cliente firmados por su CA empresarial.

## Paso 5: Verificar la cadena de confianza y la conectividad saliente

Compruebe tanto el paquete PEM como los apretones de manos TLS reales a través del proxy antes de abrir el servidor a los usuarios:

```bash
# 1. Confirmar que la CA corporativa es PEM válido e inspeccionar sujeto/vigencia
openssl x509 -in /usr/local/share/ca-certificates/corp-root-ca.crt -noout -subject -issuer -dates

# 2. Verificar una llamada HTTPS saliente a través del proxy corporativo usando ese paquete exacto
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem \
HTTPS_PROXY=http://proxy.corp.example:3128 \
curl --cacert /etc/olivares/certs/ca-bundle.pem -I https://api.github.com

# 3. Verificar salud y diagnóstico del motor
olivares readyz
olivares doctor

# 4. Revisar los registros del servicio en busca de errores de TLS o proxy
sudo journalctl -u olivares -n 100 --no-pager
```

## Solución de problemas

| Síntoma | Causa probable | Resolución |
|---|---|---|
| `x509: certificate signed by unknown authority` en forja interna o IdP | Falta la CA raíz o intermedia corporativa en el almacén del host o en `SSL_CERT_FILE` | Añada la cadena CA completa (raíz + intermedias) al almacén del SO, ejecute `update-ca-certificates` / `update-ca-trust extract` y reinicie `olivares`. |
| Los hosts internos funcionan, pero los proveedores públicos fallan con `unknown authority` | `SSL_CERT_FILE` apunta solo a la CA privada corporativa, reemplazando las raíces públicas | Concatene el paquete CA del SO con su CA corporativa en un único archivo, o elimine `SSL_CERT_FILE` y utilice el almacén del SO actualizado. |
| `git` dentro de una sesión de agente falla TLS mientras `node` o `curl` funcionan | La CA personalizada solo se configuró en `NODE_EXTRA_CA_CERTS` y no en el almacén del host / `SSL_CERT_FILE` | Instale la CA en el almacén del SO o en `SSL_CERT_FILE` del motor para que el proxy de salida de sesión exporte automáticamente `GIT_SSL_CAINFO` junto a `SSL_CERT_FILE` y `CURL_CA_BUNDLE`. |
| Los checks locales, Postgres o llamadas loopback expiran o devuelven `502`/`403` | Faltan entradas en `NO_PROXY` y el tráfico local o interno se desvía al proxy corporativo | Añada `localhost,127.0.0.1,::1` y los nombres de host/CIDR internos en `NO_PROXY` y `no_proxy`. |
| Falla la autenticación del proxy o se exponen credenciales en registros | Caracteres especiales sin codificar o URL de proxy impresa en scripts | Mantenga las credenciales en `/etc/olivares/olivares.env` (`0640 root:olivares`), codifique caracteres reservados en URL y prefiera listas blancas IP o proxies Kerberos/mTLS cuando sea posible. |
| Falla el inicio de sesión OIDC tras rotar la CA del IdP corporativo | Se eliminó la CA anterior antes de propagar la nueva al almacén del host | Mantenga ambas CA durante la rotación, ejecute `update-ca-certificates` / `update-ca-trust extract`, valide inicios de sesión y retire la CA antigua tras el cambio. |

## Notas de seguridad y gobernanza

- **Protección contra secuestro del almacén de confianza**: Olivares AI impide que configuraciones de proyecto no confiables de un workspace sobrescriban `SSL_CERT_FILE` o `NODE_EXTRA_CA_CERTS`, y la pasarela MCP (Olivares AI Engineer) depura variables `SSL_CERT_FILE`, `SSL_CERT_DIR`, `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`, `AWS_CA_BUNDLE` y de proxy suministradas por usuarios al iniciar servidores MCP gestionados.
- **Nunca desactive la verificación TLS en producción**: Evite `--insecure` en la CLI e `insecure_skip_verify` en los ejecutores de despliegue; corregir el paquete CA preserva la validación de certificados frente a ataques de intermediario.
- **Proteja `/etc/olivares/olivares.env`**: Mantenga permisos restrictivos (`root:olivares`, modo `0640`), especialmente si `HTTPS_PROXY` incluye credenciales.

## Preguntas frecuentes (FAQ)

### ¿Debo configurar `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE` y `GIT_SSL_CAINFO` por separado para las sesiones de agentes?
No. Cuando la CA corporativa está instalada en el almacén de confianza de Linux (o configurada en `SSL_CERT_FILE` del motor), el proxy de salida por sesión de Olivares AI combina el paquete del host con la CA efímera del proxy de sesión y exporta automáticamente `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE` y `GIT_SSL_CAINFO` a cada sesión.

### ¿Conviene definir tanto las variables en mayúsculas (`HTTPS_PROXY`, `NO_PROXY`) como en minúsculas (`https_proxy`, `no_proxy`)?
Sí. `net/http` de Go comprueba primero las mayúsculas y recurre a las minúsculas, mientras que algunas utilidades y bibliotecas hijas comprueban primero las minúsculas. Definir ambas de forma coherente evita enrutamientos dispares.

### ¿Definir `HTTPS_PROXY` en el motor omite el aislamiento de red de las sesiones de Olivares AI?
No. Las sesiones nativas de agentes siguen confinadas en su propio namespace de red con filtro de sockets detrás del proxy de salida por sesión, que continúa bloqueando el acceso al loopback del servidor, las direcciones del host, las redes de contenedores y los metadatos de nube link-local (`169.254.169.254`).

### ¿Cómo verifico qué destinos deben permitir mi cortafuegos y proxy corporativo para cada herramienta de programación?
Consulte [Destinos de red por herramienta](/es/reference/network-destinations/), donde se inventarían las APIs de proveedores, los hosts de inicio de sesión del fabricante y los registros de paquetes por cada herramienta admitida.
