---
title: "Verificar el confinamiento con SELinux, AppArmor y systemd"
description: >-
  Verificar el modo Enforcing de SELinux y los dominios de política targeted,
  los perfiles de AppArmor para espacios de nombres de usuario en Ubuntu, las
  directivas de endurecimiento de systemd y los límites no-root del sistema de
  archivos en instalaciones Linux por paquete de Olivares AI.
---

**Edición:** La cuenta de servicio no-root `olivares` empaquetada, la unidad systemd endurecida `olivares.service`, el paquete de política SELinux targeted `olivares-selinux` (módulo `olivares`), el perfil de AppArmor `olivares-engine` para espacios de nombres de usuario en Ubuntu, el confinamiento por sesión mediante Landlock y espacios de nombres de Linux, y las comprobaciones de `olivares doctor` están incluidos en **Olivares AI Community** y en todas las ediciones superiores. **Olivares AI Engineer** y **Olivares AI Business** mantienen exactamente el mismo modelo de confinamiento del host Linux y añaden capacidades gestionadas de ejecución, gobernanza y cumplimiento (Business añade artefactos de contenedor FIPS/STIG, exportación SIEM/WORM de auditoría y exportación de postura). **Olivares AI Enterprise** (contrato) cubre espejos offline en entornos aislados (air-gap), múltiples entidades legales y múltiples instancias activas. En el appliance Olivares AI Server, `olivares-appliance-selinux` (módulo `olivares_appliance`) acompaña a `olivares-selinux` para confinar los servicios y puertos propios del appliance.

## Cómo separa Olivares AI la observación del confinamiento de la aplicación deny-closed

Verificar el confinamiento de un host Linux exige distinguir lo que el operador *inspecciona* fuera de banda de lo que el núcleo y el motor *imponen* al cruzar un límite:

- **Observación fuera de banda:** Ejecutar `sudo olivares doctor`, `systemctl show olivares`, `ps -eZ`, `semodule -lfull`, `getsebool`, `aa-status`, `stat` y `ausearch -m AVC` inspecciona el estado de confinamiento, los contextos SELinux, los perfiles AppArmor, las propiedades de systemd y las denegaciones del núcleo sin alterar el tráfico de agentes ni de consola.
- **Aplicación deny-closed:** Con SELinux en modo `Enforcing`, el motor (`olivares_t`) y sus dominios hijos (`olivares_tool_t`, `olivares_cmd_t`, `olivares_terminal_t`, `olivares_container_hook_t`, `olivares_container_relay_t`) quedan restringidos por el control de acceso obligatorio del núcleo (con separación MCS en `olivares_tool_t` y `olivares_cmd_t`). Antes de lanzar cualquier herramienta de agente o servidor MCP stdio, el motor elimina `CAP_NET_BIND_SERVICE` y aplica Landlock y espacios de nombres de Linux por sesión; en un núcleo sin Landlock (o sin los espacios de nombres requeridos), el inicio de sesión **deniega en cerrado** en lugar de ejecutarse sin confinamiento. Del mismo modo, los hooks respaldados por el motor (como los hooks de Claude Code) deniegan en cerrado si el motor no es alcanzable.

## Límites por edición

| Capacidad | Community | Engineer | Business | Enterprise (contrato) |
|---|---|---|---|---|
| Cuenta no-root `olivares`, unidad `olivares.service` endurecida, política SELinux `olivares-selinux`, perfil AppArmor `olivares-engine`, Landlock + espacios de nombres por sesión, comprobaciones `sudo olivares doctor` | Sí | Sí | Sí | Sí |
| Vistas locales de trazas y métricas, enlace de secretos MCP gestionados, concesiones de secretos de sesión por persona | No | Sí | Sí | Sí |
| Artefactos de contenedor FIPS/STIG, arnés OpenSCAP, exportación SIEM/WORM de auditoría, exportación de postura | No | No | Sí | Sí |
| Espejos offline air-gap, múltiples entidades legales, múltiples instancias activas | No | No | No | Sí |

## Capas de confinamiento Linux de un vistazo

| Capa | Artefacto o unidad empaquetada | Límite impuesto | Alcance de distribución |
|---|---|---|---|
| **Política SELinux targeted** | `olivares-selinux` (módulo CIL `olivares`, prioridad 200) | Confina `/usr/bin/olivares` (`olivares_exec_t` → `olivares_t`), herramientas de agente (`olivares_tool_t`), comandos (`olivares_cmd_t`), terminales (`olivares_terminal_t`) y rutas de datos (`/var/lib/olivares`, `/etc/olivares`, `/run/olivares`) | Familia RHEL, Fedora, AlmaLinux, openSUSE Leap |
| **Perfil AppArmor** | `/etc/apparmor.d/usr.bin.olivares` (`packaging/apparmor/olivares-engine.conf`) | Permite `userns` para `/usr/bin/olivares` en hosts con espacios de nombres de usuario sin privilegios restringidos, sin conceder capacidades del host | Hosts Ubuntu / Debian con restricción AppArmor de `userns` |
| **Perfil del conversor de documentos** | `/etc/apparmor.d/olivares-documents` (paquete `olivares-documents`); `olivares_documents_t` en la política SELinux | Limita el conversor de documentos a leer su propio Python, las bibliotecas del sistema y las fuentes: sin escritura, red, otros programas, directorios personales ni datos del servidor | Hosts Ubuntu / Debian con AppArmor; hosts SELinux |
| **Endurecimiento de unidad systemd** | `/usr/lib/systemd/system/olivares.service` | No-root `olivares:olivares`, `NoNewPrivileges=true`, solo `CAP_NET_BIND_SERVICE` (retirada a procesos hijos), `ProtectSystem=full`, `PrivateDevices=true` + `/dev/net/tun`, `RestrictNamespaces`, filtro de llamadas al sistema `@system-service` con `SystemCallErrorNumber=EPERM`, `UMask=0027` | Hosts `.deb` y `.rpm` con systemd |
| **Landlock y espacios de nombres por sesión** | Aplicado en el proceso antes de `exec` de herramienta/MCP | Limita las escrituras de cada sesión a su workspace, tool home y directorio temporal; aísla espacios de nombres user, net, mnt, pid e ipc; bloquea archivos núcleo de `/var/lib/olivares` y `/etc/olivares` | Todos los hosts Linux con núcleo compatible con Landlock |
| **Custodia no-root del sistema de archivos** | Scripts de postinstalación (`postinstall.sh`) | `/var/lib/olivares` pertenece a `olivares:olivares` (`0750`), `/etc/olivares/olivares.env` pertenece a `root:olivares` (`0640`), `/var/lib/olivares-package` pertenece a `root` | Paquetes `.deb`, `.rpm` y `.apk` (OpenRC) |

:::note[Alpine Linux y OpenRC]
El paquete `.apk` se ejecuta bajo OpenRC con la cuenta sin privilegios `olivares` y conserva la custodia de archivos (`/var/lib/olivares`, `/etc/olivares/olivares.env`, `/var/log/olivares.log`), pero las directivas de sandbox de systemd no aplican bajo OpenRC.
:::

## Requisitos previos

- Un host Linux con Olivares AI instalado desde paquetes oficiales `.rpm`, `.deb` o `.apk` (consulte [Instalar desde paquetes Linux](/es/how-to/install-from-packages/)).
- Privilegios de root o `sudo` para inspeccionar unidades del sistema, almacén de políticas SELinux, estado de AppArmor y propiedad de `/var/lib/olivares`.
- En hosts con política SELinux targeted: `policycoreutils`, `policycoreutils-python-utils`, `container-selinux`, `passt-selinux` y `olivares-selinux` instalados.

## Paso 1: Ejecutar `olivares doctor` como root

En una instalación por paquete, ejecute siempre `olivares doctor` con `sudo` para inspeccionar la instalación del sistema (`/var/lib/olivares`, `/usr/lib/systemd/system/olivares.service`, el estado SELinux y el cortafuegos del host) en lugar de su directorio personal:

```bash
sudo olivares doctor
```

Revise las comprobaciones de confinamiento en la salida:

| Comprobación de doctor | Qué verifica |
|---|---|
| `selinux-confinement` | Si el proceso en ejecución del motor está confinado en `olivares_t` en un host SELinux |
| `selinux-policy` | Si el módulo de política `olivares-selinux` instalado está cargado y actualizado |
| `selinux-tool-home-check` | Si los directorios tool-home llevan las etiquetas esperadas `olivares_tool_home_t` / `olivares_tool_homes_t` |
| `selinux-named-homes` | Si los directorios personales por persona bajo `/var/lib/olivares` están etiquetados para SELinux |
| `session-confinement` | Si Landlock y los espacios de nombres Linux necesarios están disponibles para iniciar sesiones |
| `document-converter-confinement` | Si el conversor de documentos se ejecuta con su perfil AppArmor o en su dominio SELinux; si falta, la comprobación avisa y la conversión sigue funcionando |
| `service-unit` / `service-overrides` | Si `olivares.service` está activo y si existen drop-ins que alteren el confinamiento |
| `service-syscall-errno` | Si se conserva `SystemCallErrorNumber=EPERM` para que las llamadas filtradas devuelvan `EPERM` en lugar de matar shells |
| `service-account` / `ownership` / `data-directory` | Si `olivares:olivares` existe y posee `/var/lib/olivares` con permisos seguros |

## Paso 2: Verificar modo Enforcing de SELinux, dominios, booleanos y etiquetas

En hosts RHEL, AlmaLinux, Fedora u openSUSE Leap con política SELinux targeted:

1. **Confirmar que SELinux está en `Enforcing` y que el módulo `olivares` está cargado:**

   ```bash
   getenforce
   sudo semodule -lfull | grep -E 'olivares'
   ```

   `getenforce` debe devolver `Enforcing` y `semodule -lfull` debe listar el módulo `olivares` (prioridad `200`, instalado como CIL desde `/usr/share/selinux/packages/targeted/olivares.cil.bz2`). En un appliance Olivares AI Server también aparecerá `olivares_appliance`.

2. **Verificar el dominio del motor en ejecución y los contextos de archivo:**

   ```bash
   ps -eZ | grep -E 'olivares'
   ls -Zd /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares
   ```

   Contextos esperados:
   - Proceso del motor en ejecución: `system_u:system_r:olivares_t:s0`
   - `/usr/bin/olivares`: `olivares_exec_t`
   - `/etc/olivares`: `olivares_etc_t` (`/etc/olivares/trust` como `olivares_trust_t` y `/etc/olivares/netfolders` como `olivares_netfolder_cred_t`)
   - `/var/lib/olivares`: `olivares_var_lib_t` (`/var/lib/olivares/workspaces` y `session-workspaces` como `olivares_workspace_t`, `/var/lib/olivares/tools` como `olivares_tool_exec_t` y `/var/lib/olivares/backups` como `olivares_backups_t`)
   - `/run/olivares`: `olivares_engine_tmp_t`

3. **Comprobar los booleanos SELinux de Olivares:**

   ```bash
   getsebool olivares_engine_bind_http olivares_engine_connect_local_models olivares_operate_runtime
   ```

   En instalaciones RPM estándar, `olivares_engine_bind_http` y `olivares_engine_connect_local_models` vienen activados (`on`) por defecto (para escuchar en el puerto `8443` y conectar con runtimes locales de modelos en `1234`, `8000` y `8080` sin modificar registros de puertos de la política base), mientras que `olivares_operate_runtime` viene en `off`. En el appliance Olivares AI Server, `olivares-appliance-selinux` asigna tipos dedicados de puerto y desactiva (`off`) los dos primeros booleanos.

4. **Auditar denegaciones AVC recientes:**

   ```bash
   sudo ausearch -m AVC,USER_AVC -ts recent 2>/dev/null | grep -i olivares || echo "No recent Olivares AVC denials"
   ```

## Paso 3: Verificar el perfil AppArmor de espacios de nombres de usuario en Ubuntu y Debian

Ubuntu 24.04+ y los núcleos Debian endurecidos restringen los espacios de nombres de usuario sin privilegios (`kernel.apparmor_restrict_unprivileged_userns=1`). El paquete `.deb` incluye el perfil AppArmor `olivares-engine` (`abi <abi/4.0>`) para `/usr/bin/olivares`, que permite `userns` para las cajas de arena de sesión sin conceder capacidades del host ni relajar el sysctl global.

1. **Comprobar el sysctl y el perfil AppArmor cargado:**

   ```bash
   sysctl kernel.apparmor_restrict_unprivileged_userns 2>/dev/null || true
   sudo aa-status | grep -E 'olivares|profiles are'
   ```

2. **Confirmar que `/usr/bin/olivares` está asociado a `olivares-engine`:**

   ```bash
   cat /proc/$(pidof olivares | awk '{print $1}')/attr/apparmor/current
   ```

   La salida debe mostrar `olivares-engine (unconfined)` (`flags=(unconfined)` se usa exclusivamente para habilitar `userns` mientras systemd, Landlock y los espacios de nombres aplican el confinamiento). Las personalizaciones locales deben colocarse en `/etc/apparmor.d/local/usr.bin.olivares` para que se conserven en actualizaciones.

## Paso 4: Verificar las directivas de endurecimiento de systemd

Inspeccione las propiedades efectivas en ejecución de `olivares.service`:

```bash
systemctl show olivares \
  -p User -p Group -p NoNewPrivileges -p CapabilityBoundingSet -p AmbientCapabilities \
  -p ProtectSystem -p ProtectHome -p PrivateTmp -p PrivateDevices -p DeviceAllow \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber -p UMask
```

Verifique que las directivas clave coinciden con la unidad empaquetada:

- `User=olivares`, `Group=olivares`, `NoNewPrivileges=yes`, `UMask=0027`
- `CapabilityBoundingSet=cap_net_bind_service` y `AmbientCapabilities=cap_net_bind_service` (permite enlazar puertos inferiores a 1024 como `443` mediante `olivares port set 443`; el motor retira esta capacidad antes de lanzar cualquier proceso hijo)
- `ProtectSystem=full`, `PrivateDevices=yes` con `DeviceAllow=/dev/net/tun rw` (necesario para `pasta`/`slirp4netns` en los espacios de nombres de red de cada sesión)
- `ProtectClock=yes`, `ProtectKernelModules=yes`, `ProtectControlGroups=yes`
- `RestrictNamespaces=user net mnt pid ipc uts`
- `RestrictSUIDSGID=yes`, `RestrictRealtime=yes`, `LockPersonality=yes`, `SystemCallArchitectures=native`, `SystemCallErrorNumber=EPERM`

:::caution[No añada `ProtectKernelTunables=true` ni `ProtectKernelLogs=true` mediante drop-in]
Ambas directivas realizan montajes bind sobre entradas de `/proc`. Cuando alguna entrada de `/proc` del motor queda cubierta, el núcleo Linux rechaza montar un `/proc` privado dentro de los espacios de nombres de sesión en servidores multiusuario, impidiendo el inicio de sesiones. La unidad empaquetada ya protege `/sys/fs/bpf`, `/sys/kernel/debug` y `/sys/kernel/tracing` mediante `ReadOnlyPaths=`, oculta `/dev/kmsg` con `PrivateDevices=true` y bloquea `syslog` en `SystemCallFilter=`. Asimismo, `ProtectHome=false`, `PrivateTmp=false` y `MemoryDenyWriteExecute=false` son intencionados para que las carpetas de sesión elegidas y los runtimes JIT Node/V8 funcionen mientras Landlock aplica el confinamiento por sesión.
:::

Para revisar la puntuación global de exposición de systemd:

```bash
systemd-analyze security olivares
```

## Paso 5: Verificar los límites y custodia no-root del sistema de archivos

Compruebe propietarios y permisos en los directorios y archivos de configuración empaquetados:

```bash
stat -c '%a %U:%G %n' \
  /var/lib/olivares \
  /etc/olivares \
  /etc/olivares/olivares.env \
  /run/olivares \
  /var/lib/olivares-package 2>/dev/null
```

Postura esperada:

| Ruta | Modo esperado | Propietario:grupo | Propósito |
|---|---|---|---|
| `/var/lib/olivares` | `750` | `olivares:olivares` | Directorio de datos del motor (base de datos, claves, workspaces); los scripts de paquete ejecutados como root nunca ejecutan `chown`/`chmod` recursivo dentro |
| `/etc/olivares/olivares.env` | `640` | `root:olivares` | Variables de entorno (`OLIVARES_EXTRA_ARGS`, rutas TLS); legible por el motor, modificable solo por `root` |
| `/run/olivares` | `755` | `olivares:olivares` | Directorio de ejecución creado por systemd; guarda `console.json` y `tls.crt` (no secretos) para `olivares login`, mientras cada proxy de sesión usa un subdirectorio `0700` |
| `/var/lib/olivares-package` | `755` o `700` | `root:root` | Estado de paquete propiedad de root, separado de la custodia de la cuenta de servicio |

Confirme que la cuenta de servicio no tiene shell de inicio de sesión interactivo:

```bash
getent passwd olivares
```

## Resolución de problemas operativos

| Síntoma | Causa | Acción |
|---|---|---|
| `olivares doctor` falla en `selinux-confinement` o `ps -eZ` muestra `unconfined_service_t` | Falta `olivares-selinux` o `/usr/bin/olivares` perdió su etiqueta `olivares_exec_t` | Instalar `olivares-selinux`, ejecutar `sudo restorecon -Rv /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares` y reiniciar `olivares`. |
| Las sesiones fallan en Ubuntu 24.04+ con `EPERM` al crear espacios de nombres de usuario | `kernel.apparmor_restrict_unprivileged_userns=1` está activo y el perfil `olivares-engine` no está cargado | Recargar el perfil con `sudo apparmor_parser -r /etc/apparmor.d/usr.bin.olivares` y reiniciar `olivares`. |
| Las sesiones dejan de iniciarse tras añadir un drop-in de systemd | El drop-in activó `ProtectKernelTunables=true`, `ProtectKernelLogs=true` o `ProtectSystem=strict` sin `ReadWritePaths=` | Inspeccionar con `systemctl cat olivares`, retirar las directivas incompatibles que cubren `/proc`, ejecutar `sudo systemctl daemon-reload` y reiniciar `olivares`. |
| Las terminales interactivas o herramientas terminan de inmediato con `SIGSYS` | Un drop-in eliminó `SystemCallErrorNumber=EPERM` o recortó `SystemCallFilter=` | Restaurar `SystemCallErrorNumber=EPERM` y confirmar que `sudo olivares doctor` pasa `service-syscall-errno`. |
| `olivares doctor` informa fallo de `session-confinement` por Landlock | El núcleo del host no soporta Landlock o está desactivado en los parámetros de arranque | Habilitar `landlock` en la lista LSM del núcleo (`lsm=...,landlock`) o usar un núcleo con Landlock; Olivares AI deniega el inicio de sesiones en cerrado antes que ejecutarlas sin confinamiento. |
| El servicio no arranca tras editar manualmente `/etc/olivares/olivares.env` | Los permisos o el grupo impiden la lectura por `olivares` | Ejecutar `sudo chown root:olivares /etc/olivares/olivares.env && sudo chmod 0640 /etc/olivares/olivares.env` y restaurar el contexto con `sudo restorecon /etc/olivares/olivares.env`. |

## Páginas relacionadas

- [Instalar desde paquetes Linux](/es/how-to/install-from-packages/)
- [Cambiar el puerto y el certificado TLS](/es/how-to/change-port-and-certificate/)
- [Guía de autoalojamiento](/es/how-to/self-hosting/)
- [Modelo de seguridad](/es/explanation/security/security-model/)
- [Modelo de amenazas](/es/explanation/security/threat-model/)
- [Referencia de configuración](/es/reference/configuration/)
- [Referencia de CLI](/es/reference/cli/)
