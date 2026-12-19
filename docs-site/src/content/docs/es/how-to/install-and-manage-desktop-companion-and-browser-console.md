---
title: "Instala y gestiona la consola web y el acceso PWA en escritorio y móvil"
description: >-
  Usa la consola web de Olivares AI y su PWA instalable en estaciones de
  trabajo, teléfonos y tabletas: confía en la autoridad HTTPS desde /trust,
  conéctate por LAN, VPN o túnel SSH, mantén sesiones activas entre
  dispositivos y revisa aprobaciones desde el móvil.
---

Olivares AI se ejecuta en tu servidor y se opera desde el navegador: no hace falta instalar un binario de escritorio ni un entorno de agente local en los equipos de trabajo. Todas las ediciones incluyen la consola web, la incorporación mediante `/trust`, la gestión de sesiones y las aprobaciones personales.

:::note[Límites por edición]
- **Todas las ediciones (Community, Engineer, Business):** consola web, Progressive Web App (PWA) instalable, incorporación de certificado en `/trust`, sesiones, terminales, vistas de archivos y Git, y tus propias aprobaciones.
- **Olivares AI Engineer y Business:** **Cockpit de sesiones** (varias sesiones lado a lado, paneles de terminal en vivo y aprobación del siguiente paso desde la cuadrícula).
- **Olivares AI Business:** compartición en vivo de una sesión con invitados nombrados y ajustes administrados para flotas de estaciones de trabajo.
:::

## 1. Establece la confianza HTTPS en cada dispositivo (`/trust`)

Por defecto, el servidor escucha en el **puerto 8443** y presenta un certificado firmado por su propia `Olivares AI local CA` (salvo que subas un certificado de empresa o pases `--tls-cert` y `--tls-key`). Nunca omitas las advertencias TLS del navegador: los navegadores bloquean las passkeys y la instalación de service workers/PWA en orígenes no confiables.

1. Abre `https://<server-name>:8443/trust` desde la estación de trabajo, el teléfono o la tableta. La página detecta la plataforma cliente (Windows, macOS, Linux, Firefox, Android o iOS) y muestra los pasos exactos.
2. Compara la huella **SHA-256** (y **SHA-1** en Windows) que muestra `/trust` con la huella impresa en el panel de arranque del servidor (`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` o `docker logs olivares`).
3. Descarga el certificado público de la CA (`GET /v1/server/ca.crt`) e instálalo en el almacén de confianza del sistema operativo o navegador. Si lo verificas primero desde una terminal:

```sh
curl --insecure --output olivares-ca.crt https://<server-name>:8443/v1/server/ca.crt
openssl x509 -in olivares-ca.crt -noout -fingerprint -sha256
```

Si las huellas difieren, detente y no instales el certificado. Una vez instalado, reinicia el navegador y abre `https://<server-name>:8443` con el candado TLS limpio.

Si tu servidor usa un certificado de empresa firmado por una CA corporativa o pública (`olivares certificate upload --cert chain.pem --key server-key.pem` o **Ajustes › Dirección del servidor › Certificado › Subir**), `/trust` indica que no hay ninguna CA local que instalar.

## 2. Instala la consola como PWA en escritorio o móvil

La consola publica un manifiesto de aplicación web (`/site.webmanifest`, `display: standalone`) y un service worker (`/sw.js`). Al instalarla obtienes una ventana dedicada sin pestañas del navegador:

- **Escritorio (Chrome / Edge):** abre `https://<server-name>:8443`, pulsa el icono **Instalar** en la barra de direcciones (o menú del navegador › **Enviar, guardar y compartir › Instalar página como aplicación**) y confirma.
- **Escritorio (Safari en macOS):** abre **Archivo › Añadir al Dock…** y confirma.
- **iPhone / iPad (Safari):** tras confiar en la CA local en **Ajustes › General › VPN y gestión de dispositivos** y activar la confianza total en **Ajustes › General › Información › Ajustes de confianza de certificados**, abre `https://<server-name>:8443` y toca **Compartir › Añadir a pantalla de inicio**.
- **Android (Chrome):** tras instalar la CA en **Ajustes › Seguridad › Cifrado y credenciales › Instalar un certificado › Certificado de CA**, abre `https://<server-name>:8443` y toca **Instalar aplicación** (o **Añadir a pantalla de inicio**).

## 3. Conéctate por LAN, VPN o túnel SSH

- **LAN y VPN:** asegúrate de que el puerto TCP `8443` (o `443` si lo reasignaste con `olivares port set 443` o mediante un proxy inverso) sea accesible desde las subredes cliente y rangos VPN. El puerto `8444` es solo para recolectores de telemetría gRPC; los navegadores no lo necesitan.
- **Passkeys y nombres DNS:** los navegadores solo ejecutan ceremonias WebAuthn de passkeys en un nombre DNS con un punto (por ejemplo `ai.example.lan`), nunca en una dirección IP desnuda. Declara tu nombre DNS con `OLIVARES_PUBLIC_URL=https://ai.example.lan:8443` o en **Ajustes › Dirección del servidor**.
- **Alternativa con túnel SSH:** cuando accedas al servidor por IP sin nombre DNS declarado, redirige el puerto `8443` a loopback:

```sh
ssh -L 8443:127.0.0.1:8443 <user>@<server>
```

Abre `https://localhost:8443`. La CA local del servidor siempre cubre `localhost`, permitiendo TLS limpio y passkeys a través del túnel.

## 4. Mantén la continuidad de sesión entre equipos

Las sesiones se ejecutan en procesos confinados por el sistema operativo dentro del host del motor, no en la memoria del navegador:

- Cerrar la ventana del navegador o PWA, bloquear el portátil o cambiar del equipo de oficina al de casa deja los turnos activos del agente corriendo en el servidor.
- Vuelve a abrir **Sesiones** en el navegador (o ejecuta `olivares session follow <session-name>` en una terminal) para reconectarte a la salida en vivo y al historial de conversación.
- Activa las **notificaciones del navegador** en **Inicio** o **Sesiones** para que la PWA de escritorio te avise cuando termine un turno o un agente espere aprobación.

## 5. Revisa y decide aprobaciones desde el móvil o la tableta

Cuando una sesión corre en modo **Supervisado** (bajo **Qué puede hacer el agente**) o alcanza una puerta de aprobación de política, la llamada a herramienta se pausa en el servidor hasta que una persona decida:

1. Abre la PWA en tu teléfono o tableta y ve a **Reglas** (o abre directamente la sesión en espera).
2. Revisa la solicitud pendiente: el comando o ruta exacta, el alcance objetivo y la regla que disparó la pausa.
3. Elige **Aprobar una vez** o **Denegar** (opcionalmente añadiendo una nota). En pantallas estrechas, los grafos complejos (como el grafo de cableado de capacidades en Olivares AI Engineer) se degradan automáticamente a un resumen compacto manteniendo accesibles las acciones de aprobación y los controles **Interrumpir** / **Detener**.
4. Desde una terminal, la misma cola se responde con:

```sh
olivares session approve <session> <request-id>
olivares session deny <session> <request-id> --note "Restrict to staging workspace"
```

Las solicitudes sin respuesta fallan cerrado al expirar su plazo en el servidor.
