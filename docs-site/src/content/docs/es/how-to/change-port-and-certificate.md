---
title: "Cambiar el puerto y el certificado"
description: >-
  Mueve la consola del puerto 8443 al 443 o a cualquier otro, sirve el
  certificado de tu empresa (un nombre, un comodín o una cadena de Let's
  Encrypt) o vuelve al propio del servidor, pon nginx delante y recupera el
  acceso desde el servidor si la consola deja de responder.
---

De forma predeterminada el servidor escucha en el **puerto 8443** y sirve un
certificado de **su propia autoridad**, en la que cada dispositivo confía una
vez desde la página `/trust` del servidor. Puedes cambiar uno solo: un puerto
nuevo mantiene el certificado y un certificado nuevo mantiene el puerto.

Los dos cambios necesitan administración del sistema y requieren activar antes
**Ajustes › Inicio de sesión › Comprobación adicional para acciones
administrativas** con un código de autenticador o una clave de acceso; sin ella
el servidor rechaza el cambio. Inicia sesión con `olivares login` antes de
ejecutar los comandos de la CLI que siguen. Cada cambio queda en el registro de
auditoría.

## Cambiar el puerto

**En la consola:** Ajustes › Dirección del servidor › Puerto. Escribe el
puerto, por ejemplo `443`, elige **Guardar y reiniciar** y confirma. El
servidor comprueba primero que puede escuchar allí. Después guarda el puerto y
se reinicia. La consola espera a que el servidor responda en la dirección nueva
y abre allí la misma página.

**Desde el CLI:**

```sh
olivares port show
olivares port set 443
olivares port set 0     # back to the deployment's port, 8443 by default
```

El puerto se guarda con los ajustes del servidor. Sobrevive a un reinicio y a
una actualización, y no editas ningún archivo de unidad ni de entorno. Si
guardaste una dirección del servidor en el puerto anterior, por ejemplo
`https://ai.example.lan:8443`, pasa al puerto nuevo. Lo mismo ocurre con el
nombre del certificado, el origen de las llaves de acceso y los enlaces de
invitación. Las llaves de acceso creadas antes del cambio siguen funcionando,
porque una llave de acceso pertenece al nombre del servidor, no a su puerto.
`olivares port set` también mueve el inicio de sesión guardado del propio CLI.
En el servidor, `olivares readyz` y `olivares doctor` leen el puerto nuevo del
registro del propio servidor.

El servidor rechaza un puerto en el que no puede escuchar y mantiene el que
tiene:

| Escribiste | El servidor dice |
|---|---|
| `70000`, `abc` | La consola admite puertos del 1 al 65535. |
| `0` | La consola no permite guardar el cero. El comando `olivares port set 0` o una petición `PUT /v1/server/port` con `{"port": 0}` restablece el puerto del despliegue. |
| un puerto que usa otro programa, o el 8444 (su propio puerto gRPC) | en uso |
| un puerto por debajo de 1024 en una instalación que no lo permite | no permitido (ver abajo) |

Si un arranque posterior no puede usar el puerto guardado, por ejemplo porque
otro programa lo tomó mientras el servidor estaba parado, el servidor escucha
en el 8443. Ajustes › Dirección del servidor dice entonces por qué.

`--listen` sigue indicando la interfaz. Si tu despliegue pasa un `--listen` con
un puerto distinto del 8443, por ejemplo `OLIVARES_EXTRA_ARGS="--listen=:9443"`,
manda ese puerto: la consola y el CLI lo dicen y no cambian nada. Quítalo de
`/etc/olivares/olivares.env` para gestionar el puerto desde la consola.

## Puertos por debajo de 1024, según la instalación

Los puertos por debajo de 1024, entre ellos el 443, necesitan un permiso que el
motor tiene o no según cómo se instaló:

- **deb y rpm:** la unidad del servicio da solo al motor el permiso de usarlos
  (`CAP_NET_BIND_SERVICE`); nada de lo que el motor arranca lo hereda.
  `olivares port set 443` funciona.
- **OpenRC (Alpine):** el servicio no tiene ese permiso, así que el servidor
  rechaza un puerto por debajo de 1024. Usa un puerto desde 1024 o un proxy
  inverso.
- **Contenedor:** el servidor sigue escuchando en el 8443 dentro; la gente llega
  al puerto que publica el contenedor. Cambia el mapeo, por ejemplo
  `docker run -p 443:8443` o `"443:8443"` en `ports:` de Compose, y fija
  `OLIVARES_PUBLIC_URL=https://<nombre>`. La consola y `olivares port set` lo
  dicen y no cambian nada. Consulta [Desplegar con Docker](/es/how-to/docker-deployment/).
- **La imagen de Olivares AI Server:** la consola se queda en el 8443, y el puerto 443 ya llega
  a ella por la redirección del cortafuegos. Ahí el puerto aún no se puede
  cambiar.

## Cambiar el certificado

**En la consola:** Ajustes › Dirección del servidor › Certificado › Subir. Da
la cadena del certificado y su clave privada, ambas en PEM. **Desde el CLI:**

```sh
olivares certificate show
olivares certificate upload --cert chain.pem --key server-key.pem
olivares certificate revert --yes
```

El servidor comprueba que la clave coincide y es lo bastante fuerte, que el
certificado es válido ahora y nombra la dirección del servidor, y que la cadena
llega a una autoridad. Después lo sirve sin reiniciar. Una comprobación fallida
no cambia nada.

- **Un nombre:** un certificado para `ai.example.lan` cuando la dirección del
  servidor es `https://ai.example.lan`.
- **Un comodín:** un certificado para `*.example.lan` cubre
  `https://ai.example.lan`.
- **Let's Encrypt u otra autoridad pública:** sube `fullchain.pem` (primero el
  certificado del servidor, luego los intermedios) y `privkey.pem`. Al
  renovarlo, sube el par nuevo del mismo modo.

**Revertir** aparta el par subido y vuelve a servir la autoridad propia del
servidor, sin reiniciar. Los dispositivos que solo confían en la autoridad de
tu empresa avisan hasta que confían en la del servidor desde `/trust`.

## Que el servidor renueve su certificado

Si su proveedor de DNS es uno de los que el servidor admite, el servidor puede
obtener un certificado para su propia dirección de Let's Encrypt (u otra
autoridad ACME) y renovarlo 30 días antes de que caduque. Demuestra el nombre
con un registro TXT que publica su proveedor de DNS, así que no necesita ningún
puerto público. Hoy se admite Cloudflare, con un token de API que pueda editar
los registros DNS de su zona.

Antes, guarde en Ajustes › Dirección del servidor la dirección que escribe la
gente, como un nombre `https`. El certificado debe nombrar esa dirección. Un
despliegue que fija su propio par con `--tls-cert` y `--tls-key` lo conserva:
cámbielo allí.

**En la consola:** Ajustes › Dirección del servidor › Un certificado que el
servidor renueva por sí mismo. Indique la dirección de contacto, el proveedor de
DNS y su token, y elija **Guardar y obtener un certificado**. El token es un
campo de contraseña y no se vuelve a mostrar. **Desde la CLI:**

```sh
olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
olivares certificate acme show
olivares certificate acme remove --yes
```

`--token-file -` lee el token de la entrada estándar. Nunca es un argumento del
comando. `--directory` nombra la dirección `https` de otra autoridad ACME; sin
él, el servidor usa Let's Encrypt. Sin `--token-file` se conserva el token
guardado antes.

- Guardar requiere administración del sistema y la comprobación adicional para
  acciones administrativas (Ajustes › Inicio de sesión). El token va al
  almacén de secretos sellado y nunca se devuelve, se registra ni se audita.
- Guardar obtiene un certificado al instante. El servidor sirve el nuevo solo
  cuando la autoridad lo ha emitido y el servidor lo ha comprobado. `olivares certificate acme show` dice cómo fue el último
  intento.
- Cada día el servidor comprueba si el certificado que sirve toca renovarse, y
  lo renueva 30 días antes de que caduque. Cada emisión queda en el registro del
  sistema.
- **Dejar de renovar** (o `acme remove --yes`) olvida los ajustes y el token. El
  certificado que se sirve ahora sigue hasta que caduque. `olivares certificate
  revert --yes` vuelve a servir la autoridad propia del servidor.

## Detrás de un proxy inverso

Los puertos TLS admiten HTTP/2. El paquete más antiguo que se ha comprobado es nginx 1.22.1 en Debian 12. El mismo archivo también pasa `nginx -t` con nginx 1.24.0 en Ubuntu 24.04.

[`deploy/reverse-proxy/nginx.conf`](https://github.com/olivaresai/olivares/blob/main/deploy/reverse-proxy/nginx.conf)
es un ejemplo completo: nginx termina TLS en el 443 con tu certificado y pasa
cada petición al servidor en `127.0.0.1:8443`. Las pruebas del servidor envían
exactamente las cabeceras que fija este archivo. En el servidor:

1. Mantenlo en su propia máquina: `OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"`.
2. Guarda la dirección del servidor que escribe la gente, **sin puerto**:
   `https://olivares.example.com`, en Ajustes › Dirección del servidor o como
   `OLIVARES_PUBLIC_URL`. Las llaves de acceso se crean y se usan en esa
   dirección exacta.
3. Configura `OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32`. El servidor
   acepta `X-Forwarded-Host`, `X-Forwarded-Proto` y `X-Forwarded-For` en
   conexiones procedentes de esa dirección. Esto incluye a otros procesos
   locales con acceso al mismo puerto de bucle local. En un host compartido,
   activa esta opción solo si el aislamiento de red o las reglas de acceso
   permiten que únicamente nginx se conecte al puerto.

Si el inicio de sesión dice que este servidor no confía en el proxy inverso, el log del servidor
nombra la dirección desde la que se conecta el proxy. Añádela a `OLIVARES_LOGIN_TRUSTED_PROXIES` y
reinicia el servidor.

Un proxy en un contenedor también puede conectarse al servidor por HTTP sin cifrar: consulta
[El proxy se ejecuta en un contenedor](/es/how-to/docker-deployment/#el-proxy-se-ejecuta-en-un-contenedor).

No cambies el puerto del servidor cuando hay un proxy delante: cambia el proxy.

## Si la consola deja de responder

En el servidor, para el motor, ejecuta la reparación y vuelve a arrancarlo:

```sh
sudo systemctl stop olivares
sudo -u olivares olivares admin address --data-dir /var/lib/olivares --actor "$USER" --reason "read the address"
sudo -u olivares olivares admin address --data-dir /var/lib/olivares \
  --port 0 --actor "$USER" --reason "console unreachable" --yes
sudo -u olivares olivares admin address --data-dir /var/lib/olivares \
  --revert-certificate --actor "$USER" --reason "wrong certificate" --yes
sudo systemctl start olivares
```

Sin opciones muestra la dirección que sirvió el último arranque y el puerto y
la dirección guardados. `--port 0` vuelve al puerto del despliegue y
`--revert-certificate` vuelve a servir la autoridad propia del servidor. Cada
reparación queda auditada con el `--actor` y el `--reason` que indiques.
