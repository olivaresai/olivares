---
title: Instalar en Windows
description: >-
  Instala Olivares AI en un PC con Windows mediante su instalador: Siguiente,
  Acepto, Finalizar. El instalador activa WSL 2, instala el servidor, lo
  arranca con Windows y lo abre a la red local. Docker Desktop y la ISO Server
  en una máquina virtual son los otros métodos.
draft: false
---

En Windows, Olivares AI se instala como cualquier otro programa de Windows: descarga un
instalador, haz clic en Siguiente, Acepto y Finalizar. El instalador hace el resto por sí
solo.

No hay compilación nativa para Windows, por decisión técnica. Lo que mantiene segura una
sesión se apoya en el kernel de Linux: confinamiento de carpetas con Landlock, espacios de
nombres de usuario y de red por sesión, seccomp, un scope de systemd (cgroup v2) y un PTY
de Linux (el almacenamiento SQLite y PostgreSQL es portable y no es el obstáculo). Un
servidor nativo para Windows se comportaría como lo hace hoy el servidor de macOS y
rechazaría todas las sesiones con HTTP 502 (`this server cannot confine sessions`); igualar a
Linux de forma nativa exigiría construir y mantener un segundo motor de confinamiento junto
al de Linux. Por eso el instalador ejecuta la misma compilación de Linux de Olivares AI en
su propio entorno WSL 2, que Windows gestiona por ti. Linux sigue siendo la plataforma
principal: consulta [Instalar desde un paquete](/es/how-to/install-from-packages/) y
[Desplegar con Docker](/es/how-to/docker-deployment/).

## El instalador

Necesita Windows 11 de 64 bits versión 22H2 (compilación 22621) o posterior, 4 GB de
memoria, 10 GB libres en la unidad del sistema y virtualización activada en el firmware. En
Windows 10 (versión 2004 o posterior) el instalador se configura solo para este PC (`LAN=0`).
En una máquina virtual, activa primero la virtualización anidada.

**1. Descarga y verifica** `OlivaresAI-Setup-<version>-x64.exe` desde la
[página de descargas](https://olivares.ai/download) (o la release en GitHub). Verifica el
archivo firmado `checksums.txt` con `cosign verify-blob` y comprueba que el SHA-256 del
`.exe` (`Get-FileHash .\OlivaresAI-Setup-<version>-x64.exe -Algorithm SHA256`) coincide con
`checksums.txt`: consulta [Verificar una release](/es/how-to/verify-a-release/). Como el
instalador GA aún no está firmado con un certificado Authenticode comercial, Windows Defender
SmartScreen muestra una advertencia de editor desconocido; confirma primero que el resumen
SHA-256 coincide y luego haz clic en **Más información -> Ejecutar de todas formas**. Inicia
sesión como el usuario de Windows que será propietario del servidor, con derechos de
administrador.

**2. Siguiente, Acepto.** Olivares AI Community es software libre bajo la licencia GNU Affero
General Public License 3.0. Engineer y Business se activan después, en la consola, con una
licencia.

**3. Instalar.** El instalador comprueba este PC y después lo hace todo solo:

- Activa la característica de Windows que necesita WSL 2 (Plataforma de máquina virtual) e
  instala el WSL de Microsoft, verificado frente a su SHA-256 y la firma de Microsoft. Si
  Windows debe reiniciarse para ello, la página de finalización ofrece reiniciar ahora y,
  tras volver a iniciar sesión, el instalador continúa por sí solo.
- Importa el entorno Linux de Olivares AI incluido dentro del instalador: Debian con systemd
  y Olivares AI, compilado por la release. No se descarga nada de terceros. El entorno no
  monta las unidades de Windows y no puede iniciar programas de Windows, de modo que una
  sesión no puede alcanzar tus archivos de Windows.
- Inicia el servidor con Windows, antes de que nadie inicie sesión.
- Abre el servidor a tu red local: red reflejada (mirrored) de WSL y reglas del Firewall de
  Windows para TCP 8443 y 8444 en redes privadas y de dominio (no en una red que Windows
  marque como pública: el instalador nombra cada red así al final, y otras máquinas no
  pueden alcanzar este PC ahí hasta que cambies una red en la que confíes a **Red privada**
  en Configuración > Red e Internet > (tu conexión) > Propiedades). Otras máquinas abren
  `https://<pc-name>.<domain>:8443`, el nombre DNS del PC, o `https://<pc-name>.local:8443`
  cuando el PC no tiene dominio. Este PC abre la misma dirección, de modo que una passkey
  creada aquí funciona en todas partes: una passkey pertenece al nombre en el que se creó.
  `PUBLICHOST=<name>` establece otro nombre.
- Restringe su carpeta `C:\ProgramData\Olivares AI` a administradores y SYSTEM: el disco del
  servidor (su base de datos, secretos y claves), los registros y lo que el instalador
  ejecuta tras un reinicio. Solo se añade en la carpeta del disco al usuario de Windows que
  es propietario del servidor, que es lo que necesita WSL.
- Hace que este PC confíe en la propia autoridad de certificación del servidor, que solo
  puede firmar para los nombres de este servidor, de modo que el navegador abre la consola
  sin advertencias.
- Añade **Olivares AI** al menú Inicio y a Configuración > Aplicaciones.

Si alguna comprobación falla, el instalador indica por qué y qué cambiar (por ejemplo, cómo
activar la virtualización en el firmware o la virtualización anidada en VMware o Hyper-V) y
no instala nada.

**4. Finalizar.** Deja marcada la opción «Abrir Olivares AI y crear el primer administrador».
El navegador abre la página del primer administrador con el token de configuración de un solo
uso ya rellenado. El token nunca se muestra, imprime ni escribe en ningún registro; llega al
navegador en la dirección, por lo que aparece un instante en la línea de comandos del
navegador, como cualquier dirección que abres, y funciona una sola vez. Continúa con
[Tu primera hora](/es/how-to/first-hour/).

Más adelante, **Olivares AI** en el menú Inicio abre la consola. Mientras aún no exista ningún
administrador, abre la página del primer administrador con un token nuevo para el usuario de
Windows que lo instaló.

### La línea de comandos del servidor, copias de seguridad y carpetas

La línea de comandos propia del servidor, `olivares`, se ejecuta dentro de su entorno Linux.
Ábrela como root desde PowerShell como administrador:

```powershell
wsl -d Olivares -u root
```

Allí eres root y no hay `sudo`: omite `sudo` en los comandos Linux de las demás páginas.

**Copia de seguridad.** El servidor en ejecución registra cada copia de seguridad en su
registro firmado, así que inicia sesión una vez primero (te pide correo electrónico y
contraseña) y luego ejecuta el bloque de SQLite de
[Copias de seguridad y restauración](/es/how-to/backup-and-restore/) sin `sudo`:

```sh
olivares login
install -d -m 0700 /var/backups/olivares
olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

Un script inicia sesión con `olivares login --email <you> --password-file -` o
`--token-file <file>`.

**Una carpeta para los usuarios del servidor.** El entorno no ve las unidades de Windows,
por lo que la carpeta que registras en la consola (Archivos > Añadir carpeta) se crea dentro
de él, con la cuenta del servidor como propietaria. En PowerShell como administrador, por
ejemplo:

```powershell
wsl -d Olivares -u root -- install -d -o olivares -g olivares /srv/projects
```

Después añade `/srv/projects` en Archivos > Añadir carpeta.

### Actualizar

Ejecuta el instalador de la versión más reciente. Actualiza el servidor en el sitio y
conserva usuarios, carpetas, secretos y el registro. Un instalador anterior a la versión del
PC, o anterior a los datos que conservó una desinstalación, se niega y no cambia nada.

### Desinstalar

Configuración > Aplicaciones > Olivares AI > Desinstalar. Pregunta si deseas conservar tus
datos:

- **Sí** conserva el disco del servidor en `C:\ProgramData\Olivares AI\Kept data`. Volver a
  instalar Olivares AI lo restaura tal como estaba.
- **No** lo elimina todo, incluida la carpeta `Olivares AI` que la entrada del menú Inicio de
  cada persona creó en su `%LOCALAPPDATA%`. El registro de desinstalación queda en
  `%TEMP%\OlivaresAI-uninstall.log`.

En ambos casos elimina el programa, el entorno Linux, la entrada del menú Inicio, el arranque
con Windows, las reglas del firewall y la autoridad de certificación de confianza. WSL en sí
permanece, porque otros programas pueden usarlo.

### Instalación silenciosa

Para TI: ejecuta el instalador desde una consola con privilegios elevados, con la sesión
iniciada como el usuario de Windows que será propietario del servidor. El registro está en
`C:\ProgramData\Olivares AI\Logs`.

```powershell
.\OlivaresAI-Setup-<version>-x64.exe /quiet PUBLICHOST=ai.example.com
```

<!-- silent-options -->
| Opción | Efecto |
| --- | --- |
| `/quiet` | Sin ventana (`/S` es lo mismo). Windows se reinicia solo si WSL 2 lo necesita y el instalador termina tras volver a iniciar sesión el mismo usuario. |
| `/S` | Lo mismo que `/quiet`. |
| `/norestart` | No reiniciar nunca. El código de salida 3010 indica que hace falta un reinicio; el instalador termina en el siguiente inicio de sesión. |
| `/resume` | Usado por el propio instalador tras el reinicio. |
| `PUBLICHOST=<name>` | El nombre que escriben otras máquinas, puesto en el certificado del servidor. Por defecto es el nombre de este PC. Las passkeys necesitan un nombre DNS. |
| `LAN=` | `LAN=0`: solo este PC, sin reglas de firewall. Por defecto es `1`, la red local. |
| `AUTOSTART=` | `AUTOSTART=0`: no iniciar con Windows. Por defecto es `1`. |
| `OPEN=` | `OPEN=1`: abrir la consola al final. Por defecto es `1` con ventana y `0` en modo silencioso. |
| `LOG=<file>` | Escribir el registro de instalación en este archivo. |
| `KEEPDATA=` | Para `uninstall.exe`: `KEEPDATA=0` elimina los datos. Por defecto en modo silencioso es `1`, conservarlos. |
| `/D=<folder>` | La carpeta del programa, al final de la línea. Por defecto es `C:\Program Files\Olivares AI`. |
<!-- /silent-options -->

Códigos de salida: `0` instalado, `3010` hace falta reiniciar, `1` falló (la causa está en el
registro), `2` cancelado. Desinstala en silencio con
`"C:\Program Files\Olivares AI\uninstall.exe" /S`; conserva los datos salvo que añadas
`KEEPDATA=0`.

## Un comando en PowerShell (install.ps1)

El mismo resultado que el instalador, desde un script en lugar de un instalador: `install.ps1`
coloca la compilación de Linux en su propia distribución WSL 2 llamada `Olivares`, la inicia
con Windows, la hace accesible desde la red local y abre la consola en el navegador. Los
requisitos son los del instalador anterior.

Abre PowerShell con **Ejecutar como administrador**, en el escritorio de este PC, con la
sesión iniciada como el usuario de Windows que será propietario del servidor, y ejecuta ambas
líneas. La primera permite a Windows PowerShell 5.1 usar TLS 1.2, necesario para la descarga;
PowerShell 7 no la necesita y no causa ningún problema allí.

```powershell
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
irm https://olivares.ai/olivares/install.ps1 | iex
```

Lo que comprueba antes de instalar nada: la base Debian es la imagen WSL de Debian de
Microsoft, rechazada salvo que su SHA-256 coincida con el del manifiesto de distribuciones
WSL de Microsoft; Olivares AI es el propio `.deb` de la release, instalado dentro de la
distribución solo después de que cosign haya verificado `checksums.txt` frente a la identidad
del flujo de release y el paquete coincida con su fila allí, igual que en Linux. No instalas
cosign tú mismo: el script descarga una copia fijada y verificada por suma de comprobación
dentro de la distribución. Se detiene en el primer fallo e indica su causa. Volver a
ejecutarlo es seguro: conserva la distribución y sus datos, instala una release más nueva
sobre la anterior y reescribe la configuración.

Para pasar opciones, ejecuta el script descargado como un bloque de script:

```powershell
& ([scriptblock]::Create((irm https://olivares.ai/olivares/install.ps1))) -Network PortProxy
```

| Opción | Valor por defecto | Qué hace |
| --- | --- | --- |
| `-Version` | la última release | La release a instalar, como `MAJOR.MINOR.PATCH` (desde `1.0.0`<!-- release-fixed -->). |
| `-Network` | `Mirrored` | `Mirrored`: red reflejada de WSL (Windows 11 22H2 y posterior) y una regla de firewall de Hyper-V. `PortProxy`: un proxy de puertos de Windows hacia la dirección de la distribución, actualizado en cada arranque. `None`: solo este PC, en `https://localhost:8443`. |
| `-PublicHost` | nombre completo de este PC | El nombre o dirección que escriben otras máquinas. Las passkeys necesitan un nombre DNS; una dirección IP solo funciona para iniciar sesión con contraseña. |
| `-Name` | `Olivares` | El nombre de la distribución WSL. |
| `-Dir` | `%LOCALAPPDATA%\Olivares` | La carpeta que guarda el disco de la distribución. |
| `-NoAutostart` | desactivado | No iniciar Olivares AI al arrancar Windows. |
| `-NoBrowser` | desactivado | No abrir la consola al terminar. |

Para eliminarlo, en PowerShell como administrador, retira la tarea de arranque, las reglas
de red y la distribución. Anular el registro de la distribución elimina su disco con todos
los datos del servidor, así que haz copia de seguridad antes
([Copias de seguridad y restauración](/es/how-to/backup-and-restore/)). Con otro `-Name` o
`-Dir`, pon los tuyos en `$name` y `$dir`.

```powershell
$name = 'Olivares'; $dir = Join-Path $env:LOCALAPPDATA 'Olivares'
Unregister-ScheduledTask -TaskName "Olivares AI ($name)" -Confirm:$false -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName "Olivares AI ($name) port proxy" -Confirm:$false -ErrorAction SilentlyContinue
Get-NetFirewallHyperVRule -Name 'Olivares-AI' -ErrorAction SilentlyContinue | Remove-NetFirewallHyperVRule
Get-NetFirewallRule -DisplayName 'Olivares AI (WSL 2 port proxy)' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
foreach ($p in 8443, 8444) { netsh interface portproxy delete v4tov4 listenaddress=0.0.0.0 listenport=$p | Out-Null }
wsl --unregister $name
Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
```

En modo `Mirrored`, el script también estableció `networkingMode=mirrored` y
`hostAddressLoopback=true` en `%USERPROFILE%\.wslconfig`. Esos ajustes se aplican a todas
las distribuciones WSL, por lo que la desinstalación los deja; borra esas dos líneas tú mismo
si nada más las necesita.

## Otros métodos

| Método | Úsalo cuando |
| --- | --- |
| [Un comando en PowerShell](#un-comando-en-powershell-installps1) | Quieres el resultado del instalador desde un script o necesitas sus opciones. |
| [WSL 2, paso a paso](#wsl-2-paso-a-paso) | Gestionas tu propia distribución WSL. |
| [Docker Desktop y Compose](#docker-desktop-y-compose-en-windows) | Docker Desktop ya está instalado. El archivo Compose publicado ejecuta el contenedor. |
| [La ISO Server en una máquina virtual](#la-iso-server-en-hyper-v-o-vmware) | Una organización quiere una imagen de servidor en un host Windows con Hyper-V o VMware Workstation. |

## WSL 2, paso a paso

El mismo resultado en tu propia distribución Ubuntu 24.04, un sistema que la puerta de
instalación de la release cualifica para el paquete `.deb` (consulta
[cualificación de instalación](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification)).

**1. Instala la distribución.** En PowerShell como administrador. Reinicia si Windows lo
pide, luego abre Ubuntu una vez y crea el usuario de Linux:

```powershell
wsl --install -d Ubuntu-24.04
```

**2. Activa systemd.** El paquete inicia el servidor como un servicio systemd. En la shell de
Ubuntu:

```sh
ps -p 1 -o comm=
```

Si imprime `systemd`, pasa al paso 3. Si imprime cualquier otra cosa, añade la configuración
(si `/etc/wsl.conf` ya tiene una sección `[boot]`, pon la línea allí en su lugar), luego
reinicia la distribución desde PowerShell y abre Ubuntu de nuevo:

```sh
printf '[boot]\nsystemd=true\n' | sudo tee -a /etc/wsl.conf
```

```powershell
wsl --shutdown
```

**3. Instala Olivares AI.** En la shell de Ubuntu, ejecuta los bloques de Debian y Ubuntu de
la [sección Install de INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#install).
Verifican la release antes de instalarla y el paquete inicia el servicio. Necesitan `cosign`
en el `PATH`: instálalo primero desde las releases del proyecto Sigstore, porque los bloques
se detienen sin él.

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep " olivares_${tag}_linux_amd64.deb\$" checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_${tag}_linux_amd64.deb && sudo systemctl enable --now olivares
```

**4. Genera el token de configuración y abre la consola.** En la shell de Ubuntu (el journal
nunca muestra el token):

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

Después, en PowerShell, abre la consola en el navegador de Windows:

```powershell
Start-Process https://localhost:8443
```

En `doctor`, `session-confinement` `ok` significa que las sesiones se ejecutan confinadas,
como en Linux. Si falla, la sesión se rechaza y nunca se ejecuta sin confinamiento. Continúa
con [Tu primera hora](/es/how-to/first-hour/).

**5. Llega desde otra máquina de la red local.** WSL 2 coloca la distribución detrás de NAT
por defecto, y una dirección NAT no es accesible desde la red local. Usa red reflejada
(mirrored). En PowerShell:

```powershell
Add-Content "$env:USERPROFILE\.wslconfig" "[wsl2]`nnetworkingMode=mirrored`n[experimental]`nhostAddressLoopback=true"
wsl --shutdown
```

Si `.wslconfig` ya tiene una sección `[wsl2]` o `[experimental]`, pon la línea debajo de ella
en su lugar. `hostAddressLoopback` permite a este PC alcanzar el servidor en su propio
nombre, igual que las demás máquinas. El modo reflejado queda detrás del firewall de Hyper-V,
que rechaza el tráfico entrante por defecto. Permite ambos puertos en PowerShell como
administrador:

```powershell
New-NetFirewallHyperVRule -Name Olivares -DisplayName "Olivares AI (WSL 2)" -Direction Inbound `
  -VMCreatorId '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}' -Protocol TCP -LocalPorts 8443,8444 -Action Allow
```

Indica al servidor la dirección que escribe la gente (consulta
[la dirección en la que un navegador alcanza la consola](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#the-address-a-browser-reaches-the-console-at)).
Usa el nombre DNS completo del PC Windows para que funcionen las passkeys, o
`<pc-name>.local` cuando no tenga dominio (una dirección IP solo sirve para iniciar sesión
con contraseña). En la shell de Ubuntu:

```sh
echo 'OLIVARES_PUBLIC_URL=https://<windows-dns-name>:8443' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

A partir de entonces, abre `https://<windows-dns-name>:8443` también en este PC: una passkey
pertenece al nombre en el que se creó, y una creada en `https://localhost:8443` no funciona
en el nombre del PC. Después sigue [tu primera hora](/es/how-to/first-hour/) desde la otra
máquina.

Si la compilación de Windows es anterior a 22621 o el modo reflejado no funciona, usa un proxy
de puertos sobre la configuración NAT por defecto. Elimina antes la línea
`networkingMode=mirrored`. En PowerShell como administrador:

```powershell
$wsl = ((wsl -d Ubuntu-24.04 hostname -I).Trim() -split ' ')[0]
foreach ($port in 8443, 8444) {
  netsh interface portproxy add v4tov4 listenaddress=0.0.0.0 listenport=$port connectaddress=$wsl connectport=$port
}
New-NetFirewallRule -DisplayName "Olivares AI (WSL 2)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow
```

La distribución recibe una dirección nueva cada vez que arranca WSL, así que repite la primera
línea y el bucle después de cada arranque.

**6. Inícialo con Windows.** Una distribución WSL 2 solo se ejecuta mientras algo la mantiene
abierta. Una tarea programada la mantiene abierta desde el arranque, antes de que nadie
inicie sesión. En PowerShell como administrador:

```powershell
$action = New-ScheduledTaskAction -Execute wsl.exe -Argument '-d Ubuntu-24.04 --exec /usr/bin/sleep infinity'
$trigger = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType S4U
Register-ScheduledTask -TaskName 'Olivares AI (WSL 2)' -Action $action -Trigger $trigger -Principal $principal
```

## Docker Desktop y Compose en Windows

Necesita Docker Desktop for Windows con el backend WSL 2 y Git (consulta
[Git](https://git-scm.com/downloads)). Docker Desktop tiene sus propios términos de licencia:
léelos antes de usarlo en el trabajo. Esta ruta ejecuta la pila Compose de `deploy/compose/`
desde un clon del repositorio, sin el paso de AppArmor que realiza un host Linux: ese paso
comprueba un archivo que solo existe en un host Linux, y un host Windows no tiene ninguno en
el que cargar un perfil.

**1. Arranca la pila.** En PowerShell, con Docker Desktop en ejecución. El clon toma la
etiqueta de la última release, de modo que el archivo Compose coincide con la release:

```powershell
$tag = (curl.exe -fsSI -o NUL -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) -replace '.*/'
if (-not $tag) { throw "could not read the latest release" }
git clone --depth 1 --branch $tag https://github.com/olivaresai/olivares.git
cd olivares
$name = [string][System.Net.Dns]::GetHostEntry('').HostName
if (-not $name) { throw 'this PC has no name: give it one, or the name IT gives it in DNS, and run this block again' }
if (-not ((Test-Path deploy/compose/.env) -and (Select-String -Quiet -Pattern '^OLIVARES_PUBLIC_URL=' -Path deploy/compose/.env))) {
  Add-Content deploy/compose/.env "OLIVARES_PUBLIC_URL=https://$($name.ToLowerInvariant()):8443"
}
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

La línea `Add-Content` guarda en `deploy/compose/.env` la dirección que abren otras máquinas:
el nombre completo de este PC, tal como lo resuelve Windows. `Test-Path` va primero porque un
clon recién hecho aún no tiene `.env`, y Windows PowerShell 5.1 detiene `Select-String` ante
un archivo inexistente incluso con `-ErrorAction SilentlyContinue`; el bloque funciona igual
en PowerShell 7. Si se vuelve a ejecutar, el bloque conserva la línea que escribió. Dentro del
contenedor, el servidor solo ve el nombre propio del contenedor, de modo que su certificado,
la dirección que imprime y sus passkeys siguen `OLIVARES_PUBLIC_URL`, mientras
`https://localhost:8443` sigue funcionando en este PC. Las passkeys necesitan ese nombre: una
passkey pertenece a un nombre, nunca a una dirección IP, así que con una dirección declarada
aquí no se podría registrar ni usar ninguna passkey, ni siquiera en localhost. Otras máquinas
deben resolver el nombre: el DNS de la red (pide a TI que lo añada) o el archivo hosts de
cada máquina. Para usar otro nombre, edita esa línea antes de `up`.

**2. Lee el token de configuración y abre la consola:**

```powershell
docker compose -f deploy/compose/docker-compose.yml logs olivares | Select-String -Context 0,20 'FIRST-BOOT SETUP'
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares doctor
Start-Process https://localhost:8443
```

En `doctor`, `session-confinement` `ok` significa que las sesiones se ejecutan confinadas,
como en Linux. Si falla, el kernel de Docker Desktop no ofrece Landlock: la consola y la API
funcionan, y cualquier sesión se rechaza y nunca se ejecuta sin confinamiento (consulta el
confinamiento de sesiones en Docker Desktop en `deploy/compose/README.md`).

**3. Trabaja en una carpeta de proyecto.** Establece la carpeta antes de `up`, en la misma
ventana de PowerShell, apuntando a una carpeta dedicada bajo una ruta compartida por Docker
Desktop:

```powershell
$env:OLIVARES_PROJECT_DIR = 'C:\Users\you\code\my-app'
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

Después comprueba una vez que el usuario del contenedor puede escribir en ella, con la carpeta
que vas a usar:

```powershell
docker run --rm --user 65532:65532 -v "${env:OLIVARES_PROJECT_DIR}:/project" --entrypoint touch `
  (docker compose -f deploy/compose/docker-compose.yml config --images) /project/.olivares-write-test
Remove-Item "$env:OLIVARES_PROJECT_DIR\.olivares-write-test"
```

`Permission denied` significa que una sesión puede leer la carpeta y no puede modificarla. No
amplíes los permisos de la carpeta para solucionarlo. Consulta «Work on a host project folder»
en `deploy/compose/README.md`.

**4. Llega desde otra máquina de la red local.** Docker Desktop publica los puertos en todas
las interfaces de Windows, y el firewall de Windows decide quién entra. La dirección que
abren otras máquinas es la que el paso 1 escribió en `deploy/compose/.env`. Abre ambos puertos
en redes privadas y de dominio, como hace el instalador, en PowerShell como administrador:

```powershell
New-NetFirewallRule -DisplayName "Olivares AI (Docker Desktop)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow -Profile Domain,Private
```

La regla deja cerrada cualquier red que Windows marque como pública. Si otras máquinas no
pueden alcanzar este PC, comprueba la categoría de su red en Configuración > Red e Internet >
(tu conexión) > Propiedades y cámbiala a **Red privada** cuando sea una red de confianza.

**Inícialo con Windows.** El archivo Compose define `restart: unless-stopped`, por lo que
Docker vuelve a iniciar el contenedor cada vez que arranca el motor de Docker, salvo que lo
hayas detenido con `docker compose stop` o `down`. Docker Desktop arranca cuando una persona
inicia sesión, no en el arranque del sistema. Configúralo para iniciarse al iniciar sesión
(Settings, General).

## La ISO Server en Hyper-V o VMware

Olivares AI Server es una imagen Linux que instala Olivares AI Community sobre AlmaLinux 10 y
lo inicia en el primer arranque. Necesita una CPU con x86-64-v3 (en una máquina virtual,
asigna al invitado la CPU del host), 2 vCPUs, 2 GiB de memoria, 12 GiB de disco y red
durante la instalación: el instalador descarga sus paquetes.

**1. Descarga y comprueba la imagen.** Descarga la ISO y `SHA256SUMS-server` de una release
desde [downloads.olivares.ai/server](https://downloads.olivares.ai/server/) (la más reciente
aparece marcada como «latest») en una carpeta, por ejemplo `C:\iso`. La página de la release
en [Server releases](https://github.com/olivaresai/olivares-server/releases) en GitHub
contiene el mismo archivo de sumas de comprobación, las notas de la release y un enlace a cada
imagen. Ejecuta el bloque de suma de comprobación de
[verificar una release](/es/how-to/verify-a-release/#verificar-una-imagen-server) en una shell
de [WSL 2](#wsl-2-paso-a-paso) dentro de esa carpeta (`cd /mnt/c/iso`). Continúa solo si la
ISO devuelve `OK`.

**2a. Hyper-V.** Necesita Windows 11 Pro, Enterprise o Education con la característica Hyper-V
activada y un conmutador virtual externo (Administrador de Hyper-V, Administrador de
conmutadores virtuales) para que la red local alcance la VM. En PowerShell como administrador,
sustituye `<external switch>` por su nombre:

```powershell
$name = 'olivares-server'
New-VM -Name $name -Generation 2 -MemoryStartupBytes 2GB -NewVHDPath "C:\Hyper-V\$name.vhdx" `
  -NewVHDSizeBytes 12GB -SwitchName '<external switch>'
Set-VMProcessor -VMName $name -Count 2
Add-VMDvdDrive -VMName $name -Path 'C:\iso\olivares-appliance-server-amd64.iso'
Set-VMFirmware -VMName $name -SecureBootTemplate MicrosoftUEFICertificateAuthority `
  -FirstBootDevice (Get-VMDvdDrive -VMName $name)
Start-VM -Name $name
vmconnect.exe localhost $name
```

La memoria y el disco son los mínimos anteriores. Asigna más de ambos a un servidor que
vayas a mantener.

**2b. VMware Workstation.** Crea una máquina virtual a partir de la ISO con estos ajustes: un
invitado Linux de tipo kernel 6.x de 64 bits, firmware UEFI, 2 procesadores, 2 GiB de memoria,
un disco de 12 GiB y un adaptador de red en puente (VM, Settings, Network Adapter, Bridged).
Después enciéndela.

**3. Instala y luego abre la consola.** El instalador te pide establecer una contraseña para
root o dejar root bloqueado y usar el administrador que crea. Un nombre de host vacío pasa a
ser `olivares`. Cuando el sistema instalado arranque, abre
`https://<address of the VM>:8443` desde cualquier máquina de la red local y sigue
[tu primera hora](/es/how-to/first-hour/).
