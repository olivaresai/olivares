---
title: "Auditar el endurecimiento de la unidad systemd y el aislamiento"
description: >-
  Inspecciona y verifica la postura de seguridad de la unidad systemd de
  Olivares AI, sus capacidades, filtros de syscalls y confinamiento Linux por
  sesión.
---

:::note[Edición]
El endurecimiento a nivel de servicio `systemd` y el confinamiento por sesión en el kernel Linux (Landlock, seccomp, namespaces de usuario/red/montaje/PID/IPC e integración con SELinux o AppArmor) forman parte de la base de seguridad en **todas las ediciones** (Olivares AI Community, Engineer y Business).
:::

Cuando instalas Olivares AI mediante paquetes `.deb`, `.rpm`, Arch o `install-service.sh --system`, el servidor se ejecuta bajo una unidad endurecida `olivares.service`. Los equipos de seguridad y operaciones Linux suelen necesitar auditar esa unidad frente a líneas base internas (`systemd-analyze security`), justificar por qué ciertas directivas tienen sus valores actuales y verificar que el confinamiento por sesión esté activo en el host. Esta guía ofrece los comandos exactos de inspección, la tabla directiva por directiva y patrones seguros de drop-in.

## 1. Dos capas de aislamiento en Linux

Olivares AI aísla las cargas de trabajo en dos capas diferenciadas en lugar de depender de un único sandbox global de la unidad:

1. **La capa de servicio (`olivares.service`):** Confina el proceso principal del motor bajo un usuario y grupo dedicados `olivares`, umask estricta, capacidades mínimas, rutas del sistema de solo lectura, restricción de namespaces y filtro de syscalls nativo.
2. **La capa por sesión (confinamiento en el kernel):** Antes de lanzar cualquier herramienta de agente, terminal de carpeta, comando Git o servidor MCP stdio, el motor confina el proceso hijo en sus propios namespaces de usuario y red detrás de un proxy por sesión, aplica una política Landlock de sistema de archivos acotada a la carpeta de la sesión y al home de la herramienta, y adjunta un filtro seccomp que bloquea sockets Unix del host y escapes de namespace. En servidores de dos o más personas, cada sesión recibe también sus propios namespaces PID e IPC.

Si falla la configuración de namespaces, seccomp o Landlock, el lanzamiento de la sesión se rechaza antes de ejecutar la herramienta. En Alpine Linux los paquetes `.apk` se ejecutan bajo OpenRC en lugar de `systemd`, por lo que las directivas de unidad `systemd` no aplican allí, aunque el confinamiento por sesión en el kernel sigue vigente.

## 2. Inspeccionar la unidad activa y la postura del host

Ejecuta estos comandos de solo lectura en el host de Olivares AI para capturar la unidad vigente, la puntuación de exposición de `systemd`, las propiedades efectivas y el diagnóstico de confinamiento:

```bash
# 1. Mostrar la unidad efectiva junto con cualquier override drop-in
systemctl cat olivares.service

# 2. Evaluar la puntuación de exposición systemd y el detalle por control
systemd-analyze security olivares.service

# 3. Inspeccionar valores efectivos exactos de las directivas de endurecimiento
systemctl show olivares.service \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p ProtectSystem -p ProtectHome -p PrivateTmp \
  -p PrivateDevices -p DeviceAllow -p BindPaths \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p ReadOnlyPaths -p ReadWritePaths \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber \
  -p CapabilityBoundingSet -p AmbientCapabilities

# 4. Ejecutar la comprobación integrada de host y confinamiento de Olivares AI
olivares doctor
```

Usa `systemctl show` como fuente de verdad de auditoría: refleja tanto la unidad empaquetada como cualquier override local en `/etc/systemd/system/olivares.service.d/*.conf`.

## 3. Verificar cada directiva `systemd` incluida

Compara la salida de `systemctl show olivares.service` con la línea base enviada en `olivares.service`:

| Directiva | Valor enviado | Propósito de seguridad |
|---|---|---|
| `User` / `Group` | `olivares` / `olivares` | Ejecuta el motor bajo una cuenta de servicio dedicada sin privilegios |
| `UMask` | `0027` | Evita que el servicio cree archivos legibles por todos |
| `NoNewPrivileges` | `true` | Bloquea escaladas de privilegios mediante binarios SUID/SGID o capacidades de archivo |
| `RestrictSUIDSGID` | `true` | Impide crear archivos o directorios SUID o SGID |
| `RestrictRealtime` | `true` | Bloquea clases de planificación en tiempo real |
| `LockPersonality` | `true` | Impide cambiar el dominio de ejecución de Linux |
| `ProtectSystem` | `full` | Monta `/usr`, `/boot`, `/efi` y `/etc` en solo lectura manteniendo accesibles las carpetas elegidas por el operador |
| `StateDirectory` / `StateDirectoryMode` | `olivares` / `0750` | Crea `/var/lib/olivares` con permisos restringidos (`ReadWritePaths=/var/lib/olivares`) |
| `RuntimeDirectory` / `RuntimeDirectoryMode` | `olivares` / `0755` (paquetes) o `0700` (instalador) | `/run/olivares` efímero para sockets de proxy por sesión (`0700` por proxy) y archivos no secretos `console.json` / `tls.crt` |
| `PrivateDevices` | `true` | Aísla `/dev` para que los dispositivos físicos del host y `/dev/kmsg` no sean accesibles |
| `BindPaths` / `DeviceAllow` | `-/dev/net/tun` / `/dev/net/tun rw` | Expone únicamente lectura/escritura TUN (sin `mknod`) para el enrutado en modo usuario con `pasta` o `slirp4netns` |
| `ProtectClock` | `true` | Impide modificar el reloj del sistema o del hardware |
| `ProtectKernelModules` | `true` | Bloquea la carga o descarga de módulos del kernel |
| `ProtectControlGroups` | `true` | Monta `/sys/fs/cgroup` en solo lectura |
| `ReadOnlyPaths` | `-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` | Mantiene en solo lectura los sistemas de archivos BPF, debug y tracing del kernel |
| `RestrictNamespaces` | `user net mnt pid ipc uts` | Permite solo los namespaces necesarios para sesiones, helpers de montaje y `pasta`; deniega el resto |
| `SystemCallArchitectures` | `native` | Bloquea llamadas al sistema de arquitecturas ajenas |
| `SystemCallFilter` | `@system-service` + Landlock + helpers nombrados; `~@privileged @resources` | Permite configurar Landlock y llamadas locales al namespace mientras deniega syscalls privilegiadas y de recursos |
| `SystemCallErrorNumber` | `EPERM` | Devuelve `EPERM` en llamadas denegadas en lugar de matar subprocesos normales con `SIGSYS` |
| `CapabilityBoundingSet` / `AmbientCapabilities` | `CAP_NET_BIND_SERVICE` | Permite escuchar en puertos menores a 1024 (como `443`); se descarta antes de lanzar cualquier herramienta o shell de sesión |

Confirma que `CapabilityBoundingSet` contiene solo `CAP_NET_BIND_SERVICE` (y está vacío en servicios de usuario). El motor conserva `CAP_NET_BIND_SERVICE` únicamente para sus propios listeners y la elimina antes de iniciar cualquier proceso hijo; junto con `NoNewPrivileges=true`, ninguna herramienta de agente, terminal o comando Git recibe capacidades del host.

## 4. Por qué ciertos controles están relajados intencionadamente

Escáneres automáticos como `systemd-analyze security` señalan varias directivas que Olivares AI deja abiertas a propósito. Documenta estas excepciones junto con sus controles compensatorios:

- **`ProtectHome=false` y `PrivateTmp=false`:** Los operadores suelen registrar espacios de trabajo bajo `/home` o usar rutas temporales compartidas. Una máscara global de home o `/tmp` ocultaría carpetas seleccionadas. En su lugar, Olivares AI aplica una política **Landlock** por sesión antes de ejecutar cada herramienta o servidor MCP stdio, limitando escrituras a la carpeta de sesión, el home de la herramienta y su directorio temporal mientras bloquea `/var/lib/olivares`, `/etc/olivares` y las credenciales de la cuenta del motor.
- **`MemoryDenyWriteExecute=false`:** Las herramientas de agente y servidores MCP basados en Node.js y V8 requieren memoria JIT ejecutable. Activar `MemoryDenyWriteExecute=true` rompe los entornos JIT.
- **Sin `ProtectKernelTunables=` ni `ProtectKernelLogs=`:** Ambas directivas montan sobre entradas de `/proc`. En Linux, el kernel impide que una sesión monte su propio `/proc` si alguna entrada del `/proc` padre está cubierta, lo que bloquea el arranque de sesiones en servidores con dos o más personas. Sus protecciones fuera de `/proc` se conservan explícitamente: `/sys/fs/bpf`, `/sys/kernel/debug` y `/sys/kernel/tracing` siguen en solo lectura vía `ReadOnlyPaths=`, `/dev/kmsg` no existe bajo `PrivateDevices=true` y `syslog` queda fuera de `SystemCallFilter`.
- **`BindPaths=-/dev/net/tun` con `DeviceAllow=/dev/net/tun rw`:** Necesario para que `pasta` o `slirp4netns` adjunten una pila de red en modo usuario dentro del namespace de red de cada sesión (para tráfico no HTTP como Git sobre SSH). Abrir `/dev/net/tun` no concede privilegios de red en el host porque el motor carece de `CAP_NET_ADMIN` en el host.
- **Sin restricción global `RestrictAddressFamilies=` para sesiones:** En lugar de afectar a listeners locales/IPv4/IPv6 legítimos del motor, las restricciones de sockets de sesión se aplican por sesión mediante el filtro seccomp, que bloquea la creación de `socket` `AF_UNIX` (`ssh-agent`, `gpg-agent`, socket de Docker) y familias no IP, permitiendo `socketpair` anónimo para IPC.

## 5. Verificar Landlock, seccomp, SELinux y AppArmor por sesión

Tras auditar la unidad `systemd`, verifica las capas de confinamiento del kernel que protegen cada sesión activa:

### Landlock y seccomp

1. Confirma que el kernel soporta Landlock ABI 3 o superior (Linux 6.2+) para que los perfiles de espacio de trabajo en solo lectura apliquen protección contra truncado de archivos:

```bash
uname -r
olivares doctor
```

2. Verifica que el límite seccomp y de red de sesión esté activo:
   - Cada sesión nativa y terminal de carpeta se ejecuta detrás de un proxy por sesión que bloquea loopback del host (`127.0.0.0/8`, `::1`), rangos link-local (`169.254.0.0/16`, `fe80::/10`), endpoints de metadatos en la nube (`169.254.169.254`, `fd00:ec2::254`, `fd00:ec2::23`, `fd20:ce::254`, `fd00:c1::a9fe:a9fe`, `fd00:a9fe:a9fe::1`, `fd00:42::42`, `100.100.100.200`, `168.63.129.16`, `192.0.0.192`), direcciones de interfaces del servidor y puentes de contenedores adjuntos.
   - El filtro seccomp de sesión bloquea la creación de `socket` `AF_UNIX`, `setns`, `unshare`, `clone`/`clone3` de namespaces, `ptrace`, `process_vm_readv`/`process_vm_writev`, `pidfd_getfd` e `io_uring`.

### SELinux (RHEL, Fedora, Rocky, AlmaLinux, openSUSE Leap)

En distribuciones con SELinux en modo enforcing y el paquete `olivares-selinux`, verifica el módulo de política y el dominio en ejecución:

```bash
getenforce
semodule -l | grep olivares
ps -eZ | grep olivares
```

Confirma que `getenforce` devuelve `Enforcing`, que `olivares` aparece entre los módulos cargados y que el proceso principal del motor se ejecuta en su dominio confinado y no en `unconfined_service_t`.

### AppArmor (Debian 13, Ubuntu 24.04+)

En hosts con AppArmor en modo enforcing, comprueba el estado de AppArmor y verifica que los perfiles de namespaces de usuario estén cargados en despliegues con contenedores (donde Debian 13 y Ubuntu 24.04+ restringen namespaces de usuario sin privilegios por defecto):

```bash
sudo aa-status | head -n 30
```

Para despliegues con Docker o Compose en hosts AppArmor, sigue las instrucciones de perfiles seccomp y AppArmor en [despliegue con Docker](/es/how-to/docker-deployment/).

## 6. Endurecer la unidad con un override drop-in

Si tu servidor mantiene todos los espacios de trabajo bajo un directorio dedicado fuera de `/home` y `/tmp`, y no ejecutas herramientas Node/V8 con JIT, puedes endurecer aún más la unidad con un drop-in (`sudo systemctl edit olivares.service`):

```ini
[Service]
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/olivares /srv/olivares-workspaces
```

Valida y aplica el override antes de reiniciar:

```bash
sudo systemd-analyze verify olivares.service
sudo systemctl daemon-reload
sudo systemctl restart olivares.service
olivares doctor
```

No añadas `ProtectKernelTunables=true` ni `ProtectKernelLogs=true` en un host multiusuario, y no actives `MemoryDenyWriteExecute=true` si tus operadores usan Claude Code, Codex u otras herramientas y servidores MCP basados en Node/V8.

## Relacionado

- [Endurecer un despliegue](/es/how-to/security-hardening/): valores seguros por defecto, step-up administrativo, mTLS para colectores remotos y exportación de auditoría fuera del host.
- [Instalar desde paquetes](/es/how-to/install-from-packages/): detalles de paquetes `.deb`, `.rpm`, Arch y Alpine y comportamiento de la política SELinux.
- [Despliegue con Docker](/es/how-to/docker-deployment/): perfiles seccomp y AppArmor en contenedores para confinamiento de sesiones.
- [Operar sesiones de proveedores](/es/how-to/operate-provider-sessions/): requisitos de Landlock ABI y perfiles de espacio de trabajo de solo lectura.
- [Modelo de seguridad](/es/explanation/security/security-model/): fronteras de confianza, separación de privilegios y garantías criptográficas del ledger de auditoría.
