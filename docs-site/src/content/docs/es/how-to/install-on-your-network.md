---
title: "Instala Olivares AI en tu red"
description: >-
  Instala Olivares AI en una máquina de tu red, ábrelo desde una segunda máquina
  en https://<name>:8443 sin advertencia del navegador, confía en la autoridad
  certificadora propia del servidor y crea el primer administrador.
---

Esta página es para la persona de TI que instala el servidor. Sirve para todas
las ediciones. Al final, las personas de tu red abren el servidor desde sus
propios ordenadores y existe el primer administrador.

Necesitas una máquina que permanezca encendida (el servidor), una segunda máquina
con navegador, un nombre con el que la segunda máquina llegue al servidor y
permiso para instalar un certificado en la segunda máquina. El puerto TCP 8443
del servidor debe estar abierto desde la segunda máquina. Los paquetes no abren nada en un cortafuegos del host (paso 2).

## 1. Elige el nombre que escribirá la gente

Un navegador acepta el certificado del servidor solo para un nombre que el
certificado incluye. Sin una dirección declarada, el certificado incluye
`localhost`, el nombre de host de la máquina, `<nombre de host>.local` cuando el
nombre de host no tiene punto, y cada dirección de LAN de la máquina. Con una
dirección declarada, incluye `localhost`, las direcciones de loopback y ese único
nombre o dirección IP.

Si la gente va a escribir el nombre de host o la dirección IP, puedes no configurar nada, con una excepción: un certificado de empresa que subes en **Ajustes**, **Certificado** (paso 3) exige que la dirección del servidor esté declarada antes, y la consola rechaza la subida con «The certificate has no server address to name yet» hasta que lo esté. Declara la dirección como se indica a continuación, o guárdala en **Ajustes**, **Dirección del servidor**, antes de subirlo. Si va a escribir otro nombre, por ejemplo `ai.example.lan`, decláralo antes
del primer arranque con `OLIVARES_PUBLIC_URL=https://ai.example.lan:8443`. Para
un paquete, pon la línea en `/etc/olivares/olivares.env`. Para un contenedor,
pásala con `-e`: en un contenedor ninguna interfaz tiene la dirección publicada,
así que el certificado toma el nombre solo de este ajuste. El nombre debe
resolverse al servidor desde la segunda máquina. Las passkeys necesitan un nombre
con punto, no una dirección IP.

Todavía puedes dar nombre al servidor más tarde en **Ajustes**, **Dirección del
servidor**. La consola pregunta primero «Save and restart?»: al guardar se cierran las sesiones abiertas y el servidor se reinicia. Si la autoridad del servidor no
cubre el nombre nuevo, el servidor crea una autoridad nueva y cada dispositivo
debe volver a confiar en ella, así que elige el nombre ahora.

## 2. Instala en el servidor

Instala desde el repositorio firmado de paquetes (`https://packages.olivares.ai`,
huella OpenPGP `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`):

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Ejecuta el comando en un shell POSIX (`bash`, `sh` o `zsh`; no en `fish`).

Para otros sistemas, consulta [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md). Una instalación nueva de `.deb` o `.rpm` en un host con systemd en ejecución arranca el servicio por sí sola e imprime la dirección que hay que abrir, el SHA-256 de la autoridad de certificación del servidor y el comando de abajo; los demás paquetes no arrancan nada e imprimen el comando de arranque. El servicio escucha en todas las interfaces: el puerto 8443 para la consola y la API, y el puerto 8444 para el listener gRPC que usan los colectores. Los navegadores solo necesitan el 8443.

En un host con el paquete, comprueba que el servicio está en marcha (`systemctl status olivares`; si el paquete no lo arrancó, `sudo systemctl enable --now olivares`) y genera el token de configuración de un solo uso como root en tu terminal (el journal, que otras cuentas además de root pueden leer, nunca lo muestra):

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Con el contenedor del [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker), lee el mismo panel con
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'`.

El panel muestra la dirección de la consola, el token de configuración de un solo
uso y las huellas SHA-256 y SHA-1 de la autoridad certificadora propia del
servidor. Conserva el panel para el paso 3. El token se muestra una sola vez y el
servidor guarda solo un hash de él.

Si el servidor ejecuta firewalld o ufw, abre los puertos para las otras máquinas. En firewalld, los paquetes `.deb` y `.rpm` incluyen un servicio llamado `olivares`: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. En ufw, el `.deb` incluye un perfil: `sudo ufw allow 'Olivares AI'`. El mensaje de instalación imprime el comando correspondiente cuando el cortafuegos no admite ninguno de los dos puertos, y `sudo olivares doctor` lo avisa (comprobación `host-firewall`).

## 3. Confía en la autoridad del servidor desde la segunda máquina

En el primer arranque, el servidor crea su propia autoridad certificadora, con el
nombre `Olivares AI local CA`, y firma su certificado con ella. La segunda
máquina no conoce esa autoridad, así que su navegador muestra una advertencia. No
la aceptes. Descarga en su lugar el archivo de la autoridad. Es público y no
requiere iniciar sesión:

```sh
curl --insecure --output olivares-ca.crt https://<name>:8443/v1/server/ca.crt
```

`--insecure` es aceptable solo porque el siguiente comando comprueba el archivo:

```sh
openssl x509 -in olivares-ca.crt -noout -fingerprint -sha256
```

El resultado debe coincidir con la línea SHA-256 del panel. Windows muestra solo
la huella SHA-1 al abrir el archivo; compárala con la línea SHA-1. Si los valores
difieren, detente. Después instala el archivo como autoridad de confianza:

| Sistema | Comando |
| --- | --- |
| Windows, terminal de administrador | `certutil -addstore -f Root olivares-ca.crt` |
| macOS | `sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain olivares-ca.crt` |
| Debian, Ubuntu | `sudo cp olivares-ca.crt /usr/local/share/ca-certificates/ && sudo update-ca-certificates` |
| Fedora, AlmaLinux | `sudo cp olivares-ca.crt /etc/pki/ca-trust/source/anchors/ && sudo update-ca-trust` |
| Chrome, Chromium en Linux (como cada persona; paquete libnss3-tools o nss-tools) | `certutil -d sql:$HOME/.pki/nssdb -A -t C,, -n 'Olivares AI' -i olivares-ca.crt` |

Firefox mantiene su propia lista de autoridades: en **Ajustes**, **Privacidad y
seguridad**, en **Seguridad de la conexión y del software**, abre
**Configuración avanzada** y elige **Administrar certificados**, luego
**Autoridades**, **Importar** y el archivo. El diálogo de importación no muestra
la huella: pulsa **Ver** para ver la huella SHA-256 del certificado y compararla,
cierra esa página y marca **Confiar en esta CA para identificar sitios web**. La página `/trust` de
la consola enumera los pasos para cada sistema, incluidos Android y iPhone. Una
empresa puede instalar el mismo archivo en cada ordenador con una directiva de
grupo o un perfil de gestión de dispositivos. Cierra el navegador y ábrelo de
nuevo.

Si tus dispositivos ya confían en la autoridad de un certificado que aportas
(`--tls-cert` y `--tls-key`, o una subida en **Ajustes**, **Certificado**), el
servidor no tiene autoridad propia y `/trust` indica que no hay nada que
instalar. Omite este paso.  Una subida exige que la dirección del servidor esté guardada antes (paso 1) y que la comprobación adicional para acciones administrativas esté activada; la cadena debe llegar a una autoridad, así que añade los certificados intermedios y el certificado raíz de la empresa si no es público.

## 4. Crea el primer administrador

Desde la segunda máquina, abre `https://<name>:8443`. No aparece ninguna
advertencia del navegador. Introduce el token de configuración, una dirección de
correo y una contraseña de al menos 8 caracteres. El primer administrador pasa a
ser el propietario de la primera organización. La consola inicia la sesión del
administrador. Un paso llamado **Haz segura la dirección** ofrece entonces de
nuevo la descarga del certificado y, para un nombre simple o una dirección IP, un
enlace para dar nombre al servidor. Pulsa **Continuar** para abrir **Sesiones**.

Si pierdes el token y todavía no existe ningún administrador, borra `setup.token`
en el directorio de datos (`/var/lib/olivares` en un paquete) y reinicia el
servidor. Imprime un token nuevo. El token solo abre la primera configuración.

## 5. Usa una passkey por nombre o mediante un túnel

Las passkeys requieren un nombre y un certificado válido y de confianza, nunca
una dirección IP. Abre la consola con el nombre del paso 1 y confía en la
autoridad como en el paso 3. La elevación administrativa puede pedir una passkey;
entonces también la pide la shell administrativa de Business, igual que si tu
cuenta tiene una. En los demás casos, esa shell se abre con tu contraseña y un
código de una aplicación de autenticación, también en una dirección IP. Una tarjeta
PIV sirve en ambos casos.

El túnel SSH funciona solo sin dirección de consola declarada y sin
`OLIVARES_WEBAUTHN_RPID` ni `OLIVARES_WEBAUTHN_ORIGINS`. Mantén este comando en
tu ordenador (cambia el último puerto por el del servidor; en contenedores, por
el puerto publicado del host):

```sh
ssh -L 8443:127.0.0.1:8443 <you>@<server>
```

Abre `https://localhost:8443`. El certificado del servidor siempre incluye
`localhost`. Descarga la autoridad por el túnel:
`curl --insecure --output olivares-ca.crt https://localhost:8443/v1/server/ca.crt`.
Verifícala e instálala como en el paso 3; abre la consola sin advertencias.
Registra la passkey en los ajustes de inicio de sesión. Una registrada en
`localhost` funciona allí; una registrada en el nombre funciona solo en el nombre.

Los ajustes WebAuthn explícitos tienen prioridad: usa un origen de
`OLIVARES_WEBAUTHN_ORIGINS` con certificado válido y de confianza. Para el túnel,
borra ambos ajustes y reinicia. Sin esos ajustes, una dirección declarada
(`OLIVARES_PUBLIC_URL`, `--public-url` o Dirección del servidor en Ajustes)
fija las passkeys a esa dirección: usa el nombre, no el túnel. Una IP declarada
impide las passkeys en todas partes: declara un nombre o borra la dirección
antes de usar el túnel.

No uses `sslip.io` ni `nip.io`: esos servicios DNS públicos envían la dirección
del servidor a resolutores públicos. Usa un nombre de tu red o el túnel.

## 6. Deja que el servidor obtenga un certificado público por ACME

Si el nombre del servidor está en una zona DNS pública, el servidor puede obtener
un certificado de una autoridad ACME (Let's Encrypt, salvo que indiques otra) y
renovarlo 30 días antes de que caduque. Demuestra el nombre con un registro TXT
que publica tu proveedor de DNS, así que el servidor no necesita ningún puerto
público. En **Ajustes**, **Dirección del servidor**, **Certificado**, elige
el proveedor de DNS y rellena los campos que pide. Desde un terminal, `olivares
certificate acme show` muestra los proveedores y sus campos, y `olivares
certificate acme set` los guarda. Las credenciales van al almacén sellado y no
se vuelven a mostrar. Cambiarlas exige la verificación adicional de
administración.

Cada nodo guarda sus propias credenciales del proveedor, de modo que dos
servidores que comparten una base de datos nunca leen ni borran las del otro. Un
único token de Cloudflare guardado para todo el despliegue se conserva: un nodo
sin credenciales propias lo sigue leyendo, y quitar la configuración de un nodo
no lo borra. `olivares certificate acme show` indica ese token, cuándo se guardó
y los nodos que se sabe que lo leen. Da a cada nodo sus propias credenciales con
`olivares certificate acme set`; un nodo que ya guardó las suyas no vuelve a leer
el token compartido. Después, `olivares certificate acme retire-legacy-token`
muestra los nodos que todavía lo leen, y el mismo comando con `--yes` lo borra
para todos los nodos. La retirada queda auditada. Un nodo que estuvo apagado
puede faltar en la lista, así que cambia primero todos los nodos.

## Siguiente

- [Tu primera hora](/es/how-to/first-hour/): inicia sesión en una herramienta,
  empieza una sesión en una carpeta, aprueba una acción, detén y reanuda.
- [El servidor, para el administrador de sistemas](/es/explanation/the-server-for-the-sysadmin/):
  qué guarda el servidor, quién llega a él, copia de seguridad y actualización.
- [Copia de seguridad y restauración](/es/how-to/backup-and-restore/).
