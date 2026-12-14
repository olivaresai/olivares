---
title: Inicio rápido
description: >-
  Instala Olivares AI Community, abre la consola desde otra máquina, crea el
  primer administrador, añade un proveedor, trabaja en una carpeta y comprueba
  el registro firmado.
---

Esta página te lleva por la primera hora con Olivares AI Community. Cada paso usa
solo lo que incluye la edición gratuita. Los pasos que necesitan Olivares AI Engineer
están en [su propia sección](#olivares-ai-engineer-el-mapa-de-acceso) al final.

La página es una ruta de aprendizaje en un servidor. Para todas las opciones de
instalación, consulta [autoalojamiento](/es/how-to/self-hosting/). Para el camino con
Docker Compose en detalle, consulta [tu primera hora](/es/how-to/first-hour/).

:::note[Se necesita un host Linux o Docker Desktop para las sesiones]
Las sesiones (pasos 5 y 6) necesitan un host Linux para el confinamiento a nivel de sistema operativo. Un servidor macOS nativo se niega a iniciar una sesión: responde HTTP 502 con `this server cannot confine sessions`. En un Mac (o en Windows), omite la instalación nativa de abajo y ejecuta el servidor en Docker Desktop: consulta [Docker Desktop on macOS](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop).
:::

## 1. Instalar

En un servidor Linux, instala desde el repositorio firmado de paquetes
(`https://packages.olivares.ai`, huella OpenPGP
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`).

**AlmaLinux 10 (dnf):**

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

**Debian 12 y 13, Ubuntu 24.04 y 26.04 (apt):**

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Ejecuta el comando en un shell POSIX (`bash`, `sh` o `zsh`; no en `fish`).

En una instalación por paquete, genera el token de configuración de un solo uso como root
en el terminal del servidor: `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`
(consulta [Instalar desde un paquete](/es/how-to/install-from-packages/)). El paquete ya ha
iniciado el servidor (`systemctl status olivares`): pasa al paso 2 con el nombre o la dirección de este servidor.

Para probar Olivares AI en Linux en un solo terminal sin root (en macOS, usa Docker Desktop como se indica arriba), descarga el instalador,
léelo y después ejecútalo. En Alpine, ejecuta antes `apk add curl` como root.

```bash
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sh install.sh
export PATH="$HOME/.local/bin:$PATH"
```

El instalador deja `olivares` en `~/.local/bin`, o en `/usr/local/bin` cuando puede escribir allí. Donde `~/.local/bin` no está en tu `PATH` (como en Debian, Arch y Alpine), ejecuta también la línea `export` en el segundo terminal. En hosts cuyo kernel restringe los namespaces de usuario sin privilegios mediante AppArmor (el valor por defecto en hosts con Ubuntu 24.04 y 26.04), el instalador no instala nada y explica por qué: instala desde el [repositorio APT](/es/how-to/install-from-packages/).

Después del instalador, arranca el servidor y déjalo en ejecución. Ejecuta los comandos de los pasos
siguientes en un segundo terminal:

```bash
olivares quickstart
```

`olivares quickstart` arranca el servidor con los valores predeterminados seguros: TLS
con un certificado que el propio servidor genera, sin credenciales predeterminadas y
con un almacén SQLite. Escucha en todas las interfaces, en el puerto 8443 para la
consola y en el puerto 8444 para gRPC. Imprime la dirección de la consola y un token de
configuración de un solo uso.

Para dejar la consola solo en esta máquina, añade las direcciones de loopback:

```bash
olivares quickstart --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444
```

Otros métodos de instalación están en [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md).
La comprobación de la primera hora de una versión se ejecuta en el camino con Docker
Compose.

## 2. Abrir la consola desde otra máquina

En una segunda máquina de la misma red, abre `https://<host>:8443` en un navegador.
`<host>` es el nombre o la dirección que `olivares quickstart` imprimió como
`Console (LAN)`, o, tras instalar un paquete, el nombre o la dirección de este servidor.

El navegador avisa del certificado, porque el servidor lo generó él mismo. Para
confiar en él una vez, descarga la autoridad de certificación del propio servidor y
añádela a tu navegador o a tu sistema:

```bash
curl -k -o olivares-ca.crt https://<host>:8443/v1/server/ca.crt
```

La descarga no requiere iniciar sesión. Cruza un canal en el que todavía no confías,
así que asegúrate de que estás abriendo tu propio servidor antes de añadirla.

Cada persona que usa la consola confía en el servidor una vez en su propio ordenador,
sin línea de comandos: la página `https://<host>:8443/trust` ofrece el mismo archivo y
los pasos para Windows, macOS, Linux, Firefox, Android e iPhone. Si tu empresa tiene un
certificado propio, el departamento de TI lo sube en **Ajustes**,
**Dirección del servidor**, **Certificado**, y nadie instala nada. Consulta
[instalar en tu red](/es/how-to/install-on-your-network/).

## 3. Crear el primer administrador

En la consola, introduce el token de un solo uso del paso 1, tu correo y una
contraseña. La consola inicia tu sesión y abre **Sesiones**. Mantén el token y la
contraseña en privado.

Los usuarios locales son gratuitos y no tienen límite. Invita a más personas desde la
consola cuando estés listo.

## 4. Añadir un proveedor

Abre **Herramientas de IA** (`/agent-tools`). Cada herramienta oficial muestra si está
instalada y si tiene la sesión iniciada. Instala la herramienta que quieras y completa
su propio inicio de sesión.

Para usar una clave de API o un modelo local en su lugar, abre **Herramientas**, elige
**Proveedores** y pulsa **Añadir una clave de API**. Consulta
[añadir un proveedor](/es/how-to/add-a-provider/).

## 5. Iniciar una sesión en una carpeta

1. Abre **Sesiones** y elige **Nueva sesión**.
2. Elige una herramienta lista y una carpeta del servidor.
3. Pulsa **Iniciar** y envía tu primer mensaje en la conversación.

En Linux, la sesión se ejecuta dentro del aislamiento del sistema operativo. Las
sesiones y las cuentas de cada persona son suyas, también las del administrador.

## 6. Usar el terminal, el diff y Git

Cada sesión tiene un terminal real en su carpeta. Elige **Abrir terminal** en la
sesión. **Nuevo terminal** abre otro.

La pestaña **Cambios** muestra, como diff, lo que la sesión cambió en la carpeta. La
pestaña **Archivos** explora, muestra, sube y descarga los archivos de la sesión. La
sección **Git** prepara cambios, hace commits y cambia de rama. Un push o un pull
request pide una sola aprobación para toda la publicación.

Git en el terminal solo se ejecuta en un repositorio cuya configuración no puede ejecutar un programa ni enviar credenciales a otro sitio, o en uno que usted aceptó tal como está ahora; cualquier otro se rechaza con el comando que lo acepta, `olivares git trust <path>`, o **Aceptar un repositorio Git…** en el menú del terminal. Un cambio posterior en la configuración anula la aceptación, y un agente nunca puede aceptar. Consulte [Git en el terminal de una persona](/es/reference/session-runtime-api/#git-en-el-terminal-de-una-persona-olivares-ai-community).

## 7. Comprobar el registro firmado

Olivares AI escribe un registro firmado de lo que se ejecutó. Abre **Registro de
auditoría** en la consola para leerlo. Para comprobar que el registro está intacto,
verifícalo desde la línea de comandos.

La línea de comandos necesita `curl`, `python3` y el archivo `olivares-ca.crt` que
guardaste en el paso 2. Primero lee el id de tu tenant desde el servidor. Escribe tu
propio correo y después la contraseña en el aviso. Los comandos funcionan en bash y en
zsh:

```bash
BASE=https://<host>:8443
printf 'Email: '; read -r EMAIL
printf 'Password: '; stty -echo; read -r PASSWORD; stty echo; echo
TOKEN="$(EMAIL="$EMAIL" PASSWORD="$PASSWORD" python3 -c 'import json,os;print(json.dumps({"email":os.environ["EMAIL"],"password":os.environ["PASSWORD"]}))' \
  | curl -sf --cacert olivares-ca.crt -X POST "$BASE/v1/auth/login" \
      -H 'Content-Type: application/json' --data-binary @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')"
TENANT="$(printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sf --cacert olivares-ca.crt "$BASE/v1/auth/whoami" -H @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])')"
```

Después, en el servidor, como el usuario que lo ejecuta:

```bash
olivares audit verify --tenant "$TENANT"
```

Los dos comandos de auditoría leen el directorio de datos que usa
`olivares quickstart`. Un servidor iniciado desde la unidad systemd empaquetada guarda
sus datos en `/var/lib/olivares`, que solo puede leer el usuario `olivares`: ejecútalos
como ese usuario y añade `--data-dir /var/lib/olivares`, por ejemplo
`sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$TENANT"`.

El informe es JSON. `chain` y `event_sigs` cubren todos los eventos. `status` es `ok`
cuando un checkpoint firmado cubre la cadena, y `latest_attested_at` dice cuándo se
firmó ese checkpoint. El servidor firma uno al terminar la configuración inicial, cada
vez que arranca y según un calendario, así que un servidor nuevo ya dice `ok`.
`unattested` significa que todavía no existe ningún checkpoint firmado. Eso no es
manipulación. Las entradas escritas después del checkpoint más reciente las cubre el
siguiente. Para cubrirlas ahora, escribe un checkpoint y verifica de nuevo. Con
`--strict`, el comando termina con estado 0 solo cuando el estado es `ok`:

```bash
olivares audit checkpoint --tenant "$TENANT"
olivares audit verify --tenant "$TENANT" --strict
```

## Olivares AI Engineer: el mapa de acceso

El mapa de acceso necesita Olivares AI Engineer. Nada de los pasos anteriores lo usa.

Un servidor con Olivares AI Community rechaza toda petición al mapa de acceso, también
las de lectura. Responde `403` con el código `edition_required` y nombra
Olivares AI Engineer.

En un servidor con una licencia de Olivares AI Engineer
([instalar una licencia](/es/how-to/install-a-license/)), el mapa de acceso está
desactivado en un servidor nuevo. Un administrador activa **Mapa de acceso** en
**Ajustes > Módulos** y elige **Aplicar**. El cambio se aplica al instante y ninguna
sesión activa se detiene. Después, dos peticiones leen el grafo y su desviación
Permitted-vs-Observed:

```bash
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/graph?limit=200" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/drift" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
```

En un servidor con Olivares AI Community, como en esta comprobación, las dos peticiones
imprimen el `403`.

`$BASE`, `$TOKEN` y `$TENANT` son los del paso 7. El grafo solo es tan completo como las
fuentes que conectes: consulta [conectar una fuente](/es/how-to/connect-a-source/) y la
referencia del mapa de acceso (Olivares AI Engineer). La comprobación de
esta página demuestra el rechazo en Olivares AI Community. No mide las respuestas de un
servidor con Olivares AI Engineer.

Las rutas `/v1/m/accessmap/*` no forman parte del contrato estable del núcleo de
{{core-paths}} rutas. Se publican como un documento beta aparte, la
[referencia de rutas de módulos](/reference/api-beta/).

## Comprueba esta página tú mismo

Los comandos de esta página son la prueba. Desde una copia del repositorio,
`scripts/check-docs-commands.py` lee cada bloque `bash` de esta página y de los dos
tutoriales, y ejecuta exactamente esos caracteres, en orden, sobre una instalación nueva
de un binario compilado desde el árbol. Un bloque que no debe ejecutarse está marcado en
el código fuente de la página con su motivo. La comprobación hace el paso del navegador de
crear el primer administrador con la petición de configuración, y no inicia ninguna
sesión, así que los pasos 4 a 6 no forman parte de ella. Una segunda prueba,
`TestFirstHourPagesMatchThePlacement`, comprueba los marcadores de edición y los bloques
de comandos de API de estas páginas contra la ubicación del servidor, y comprueba las
ediciones de pago nombradas contra los marcadores de su párrafo.

```bash
task smoke:quickstart
```

## Siguientes pasos

- [Tu primera hora](/es/how-to/first-hour/): la instalación con Docker Compose, paso a paso.
- [Nodo único (systemd)](/es/tutorials/getting-started/single-node/): un servicio en una máquina Linux.
- [Copia de seguridad y restauración](/es/how-to/backup-and-restore/): haz una copia de seguridad del servidor y restáuralo en una segunda máquina.
- [Endurecimiento de seguridad](/es/how-to/security-hardening/): valores predeterminados seguros y verificación de una versión.
- [Límites](/es/start/honesty-and-limits/): qué funciona hoy y qué no.
