---
title: Acceder a la consola fuera de tu LAN
description: Comprueba los datos de exposición local de la consola y usa una tailnet privada o un túnel con nombre para el acceso remoto.
---

Abre **Ajustes → Inicio de sesión y seguridad → Acceso a la consola** como administrador del
sistema. La tarjeta informa de los listeners HTTP/HTTPS y gRPC, las direcciones locales, el
transporte, la URL pública y la política de autenticación reforzada administrativa.
`olivares doctor` añade una comprobación `console-exposure` a partir del registro de inicio
guardado. Con un inicio de sesión guardado en el CLI para este motor local, también lee la política
vigente; si no, informa de la política como `not read`. La API autenticada es
`GET /v1/console/exposure`.

**La accesibilidad desde el exterior no está verificada.** Un listener o una URL declarada no
demuestra que un teléfono fuera de tu red pueda llegar al servicio. Compara las direcciones de
listener informadas con los sockets actuales del host:

```sh
ss -ltn
```

Antes de guardar una URL pública gestionada, activa un
código de autenticador o una passkey en **Autenticación reforzada administrativa**. Se rechaza una
política `none`. La autenticación reforzada no se puede bajar a `none` mientras siga registrada una
exposición pública gestionada. El arranque inicial y su recorrido de configuración protegido siguen
funcionando.

Elige el nombre de host HTTPS final antes de registrar passkeys: las passkeys están vinculadas al
nombre de host de la parte confiable (relying party) y pueden dejar de funcionar si ese nombre de
host cambia. Usa un código de autenticador para la autenticación reforzada administrativa mientras
configuras una dirección nueva, y registra después una passkey desde la dirección final.

## Acceso privado mediante una tailnet

1. Instala e inicia sesión en un cliente de Tailscale en el servidor y en el teléfono con tu propia
   cuenta de tailnet.
2. Configura [Tailscale Serve](https://tailscale.com/docs/reference/tailscale-cli/serve) para
   redirigir al listener local del motor. Usa un origen HTTPS de confianza y valida su certificado;
   el nombre de host HTTPS de Serve es la dirección que abre el teléfono. Serve es privado para tu
   tailnet; Funnel hace público un servicio.
3. Comprueba la ruta con `tailscale serve status`. Guarda la dirección HTTPS en
   **Acceso a la consola → URL pública** si quieres que Olivares AI anuncie esa dirección. Guardarla
   registra la dirección; reinicia el motor para aplicarla. Guardarla no configura Tailscale. Un
   `--public-url` explícito o `OLIVARES_PUBLIC_URL` tiene prioridad sobre la dirección guardada.
4. En el teléfono, desactiva el Wi-Fi, mantén Tailscale conectado y abre esa dirección. Inicia
   sesión y comienza una sesión para comprobar que la actividad en vivo sigue transmitiéndose.

El navegador debe confiar en el certificado HTTPS. En un navegador móvil compatible, usa
**Instalar aplicación** o **Añadir a la pantalla de inicio** para instalar la PWA de la consola.

## Acceso público mediante un túnel con nombre de Cloudflare

Crea en tu cuenta de Cloudflare un túnel con nombre gestionado de forma remota, con un nombre de host
HTTPS estable dirigido al listener local real del motor. Configura en Cloudflare la confianza en el
certificado de origen para ese listener. Usa un túnel con nombre: los
[Quick Tunnels de Cloudflare no admiten Server-Sent Events](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/),
que la consola usa para la actividad en vivo.

En un Olivares AI Server, ejecuta el conector con Docker Compose. Las imágenes del servidor incluyen
Docker y su plugin de Compose; Olivares AI no instala, inicia ni vigila el contenedor. El archivo de
Compose de abajo es `docs/compose/cloudflared/compose.yaml` en el código fuente de Olivares AI.

1. En una sesión protegida del host, crea el directorio `/var/lib/olivares-apps/cloudflared`, de
   root y con el modo `0700`, y guarda en él el archivo de Compose de abajo como `compose.yaml`.
2. Aprovisiona el token del túnel mediante esa sesión o un gestor de secretos en
   `/var/lib/olivares-apps/cloudflared/tunnel-token`: un archivo regular, no vacío, de root y con el
   modo `0600`. Mantén el token fuera de comandos, variables de entorno, capturas de pantalla y
   registros.
3. Aprovisiona `/var/lib/olivares-apps/cloudflared/origin-ca.pem` en la misma sesión protegida del
   host. Usa el `tls.crt` público del motor para su certificado autofirmado por defecto, o el
   paquete de la CA emisora para un certificado firmado por una CA. También debe ser un archivo
   regular, no vacío, de root y con el modo `0600`, y no un enlace simbólico. No copies ni expongas
   nunca `tls.key`.
   El contenedor monta este paquete de confianza público en solo lectura en
   `/run/certs/origin-ca.pem`. En **Additional application settings → TLS** de la ruta del túnel,
   establece **CA Pool** en esa ruta montada y **Origin Server Name** en un nombre DNS o una
   dirección IP del certificado del motor. Mantén desactivado **Disable TLS certificate
   verification** (`noTLSVerify=false`). Consulta los
   [parámetros TLS de origen](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/origin-parameters/)
   de Cloudflare.
4. Activa la autenticación reforzada administrativa e inicia después el conector con
   `cd /var/lib/olivares-apps/cloudflared && sudo docker compose up -d`. El contenedor lee el token
   del archivo de solo lectura `/run/secrets/tunnel-token`; no pasa el token en los argumentos.
5. Guarda el nombre de host HTTPS del túnel en **Acceso a la consola → URL pública**. Reinicia el
   motor cuando la respuesta al guardar lo exija.
6. Abre el nombre de host desde el teléfono con datos móviles, inicia sesión y confirma la actividad
   de sesión en vivo antes de instalar la PWA.

```yaml
name: olivares-cloudflared
services:
  app:
    image: docker.io/cloudflare/cloudflared@sha256:404528c1cd63c3eb882c257ae524919e4376115e6fe57befca8d603656a91a4c
    container_name: olivares-cloudflared
    restart: unless-stopped
    user: "0:0"
    network_mode: host
    command: ["tunnel", "--no-autoupdate", "--metrics", "127.0.0.1:20241", "run", "--token-file", "/run/secrets/tunnel-token"]
    volumes:
      - type: bind
        source: ./tunnel-token
        target: /run/secrets/tunnel-token
        read_only: true
        bind:
          selinux: z
      - type: bind
        source: ./origin-ca.pem
        target: /run/certs/origin-ca.pem
        read_only: true
        bind:
          selinux: z
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
```

Cloudflare Tunnel [establece conexiones salientes](https://developers.cloudflare.com/tunnel/concepts/).
El conector usa la red del host y no publica ningún puerto. firewalld es el cortafuegos del host;
comprueba sus zonas antes y después de iniciarlo:

```sh
sudo firewall-cmd --list-all
```

No hace falta ninguna regla de entrada para el túnel. `sudo docker compose down` detiene y elimina el
contenedor y conserva el token y el paquete de confianza público; bórralos tú cuando retires el
túnel. Ni el estado del contenedor ni una URL guardada demuestran que la ruta externa funciona.

Para quitar la URL pública gestionada, vacía su campo, guarda y reinicia. Una URL pública explícita
en el arranque sigue vigente hasta que cambies esa opción de arranque. Quitar la dirección guardada
no detiene una tailnet, un túnel ni un proxy inverso configurados de forma independiente; desactiva
también esa ruta mediante su propio ciclo de vida.

Una vez guardada una URL pública, la autenticación reforzada administrativa sigue siendo obligatoria,
también después de vaciar o sustituir la dirección. Los nodos en ejecución pueden seguir usando la
dirección anterior hasta el reinicio, y vaciar un campo no atestigua que una ruta externa se haya
detenido.
